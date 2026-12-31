package schemaagent

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataEdits() contract.DataEdits {
	if !s.desc.Capabilities.EditableTables {
		return contract.DataEdits{}
	}
	return contract.DataEdits{NativeReceipts: true, Saver: s.save}
}

var fixedPoint = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?$`)

func (s *Session) editValue(c contract.StructureColumn, v contract.DataValue) (string, error) {
	if v.Binary || len(v.Bytes) > 0 || v.Default || len(v.Text) > 4096 || !utf8.ValidString(v.Text) || strings.ContainsRune(v.Text, 0) {
		return "", connections.ErrInvalid
	}
	if v.Null {
		if !c.Nullable || v.Text != "" || v.Kind != "" && v.Kind != contract.Null && v.Kind != c.ValueKind {
			return "", connections.ErrInvalid
		}
		return "NULL", nil
	}
	if v.Kind != "" && v.Kind != c.ValueKind {
		return "", connections.ErrInvalid
	}
	switch c.ValueKind {
	case contract.Integer:
		bits := map[string]int{"SMALLINT": 16, "INTEGER": 32, "BIGINT": 64}[c.DataType]
		if n, err := strconv.ParseInt(v.Text, 10, bits); bits > 0 && err == nil {
			return strconv.FormatInt(n, 10), nil
		}
	case contract.Boolean:
		if v.Text == "true" || v.Text == "false" {
			return strings.ToUpper(v.Text), nil
		}
	case contract.Decimal:
		if !fixedPoint.MatchString(v.Text) {
			break
		}
		whole, frac, _ := strings.Cut(strings.TrimLeft(v.Text, "+-"), ".")
		if int64(len(strings.TrimLeft(whole, "0"))) <= *c.NumericPrecision-*c.NumericScale && int64(len(frac)) <= *c.NumericScale {
			return v.Text, nil
		}
	case contract.Text:
		// Xugu 12 strips trailing ASCII spaces on VARCHAR assignment.
		// YashanDB treats empty character literals as NULL.
		if s.desc.Kind == connections.Xugu && strings.HasSuffix(v.Text, " ") {
			break
		}
		if s.desc.Kind == connections.YashanDB && v.Text == "" {
			break
		}
		if int64(len(v.Text)) <= *c.CharacterMaxLength {
			if s.desc.Kind == connections.Vertica || s.desc.Kind == connections.Cache || s.desc.Kind == connections.GBase8s {
				return literal(v.Text), nil
			}
			if s.mode != "" {
				// A mode maps the empty string to NULL. Keep text out of
				// the dollar-quoted block and the mode-specific SQL lexer.
				if v.Text == "" && s.mode == "A" {
					return "", connections.ErrInvalid
				}
				return pgEncodedText(v.Text), nil
			}
			if s.desc.Kind == connections.Oscar {
				// Without a type, RAWTOHEX interprets the literal as hexadecimal input.
				return "CAST(" + literal(v.Text) + " AS VARCHAR(1024))", nil
			}
			return literal(v.Text), nil
		}
	}
	return "", connections.ErrInvalid
}

func (s *Session) save(ctx context.Context, id int64, schema, name string, edits []contract.DataEdit) (*contract.DataEditResult, error) {
	out := &contract.DataEditResult{RefreshRequired: true}
	if len(edits) == 0 || len(edits) > 500 {
		return out, contract.ErrDataEditLimit
	}
	if id != s.id || !s.editName(schema) || !s.editName(name) {
		return out, connections.ErrInvalid
	}
	s.editMu.Lock()
	params := s.editParams
	s.editMu.Unlock()
	if params == nil || !s.Alive() {
		return out, contract.ErrRevoked
	}
	open, cancel := context.WithTimeout(ctx, s.connectTimeout)
	defer cancel()
	tx, _, err := s.runtime.Client.OpenSession(open, params)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	// Validate the exact catalog and current object on the captured physical
	// writer. Its lifetime ends here even when the transaction is uncertain.
	writer := &Session{id: s.id, catalog: s.catalog, owner: s.owner, mode: s.mode, desc: s.desc, metadata: tx, timeout: s.timeout}
	set, err := writer.dataQuery(open, s.catalogSQL, 1)
	if err != nil {
		return out, err
	}
	if err = s.validateCatalog(contract.SQLResult{Sets: []contract.ResultSet{set}}); err != nil {
		return out, err
	}
	cancel()
	t, err := writer.lookup(ctx, id, schema, name)
	if err != nil {
		return out, err
	}
	for i, c := range t.Columns {
		t.Columns[i].ValueKind = gridKind(c.DataType)
	}
	var dialect agentbridge.GridMutation
	scope, err := writer.checkEditScope(ctx, t, &dialect)
	if err != nil {
		return out, err
	}
	if scope == "" {
		return out, contract.ErrDataReadOnly
	}
	dialect.Ident, dialect.Value = s.ident, s.editValue
	dialect.Target = s.target
	dialect.CompareText = func(col, val string) string { return "RAWTOHEX(" + col + ")=RAWTOHEX(" + val + ")" }
	if s.desc.Kind == connections.Vertica {
		dialect.CompareText = verticaCompare
	} else if s.desc.Kind == connections.Cache {
		dialect.CompareText = func(col, val string) string {
			return "%EXACT(" + col + ")=%EXACT(" + val + ") AND $LENGTH(" + col + ")=$LENGTH(" + val + ")"
		}
	} else if s.desc.Kind == connections.GBase8s {
		dialect.CompareText = func(col, val string) string {
			return col + "=" + val + " AND OCTET_LENGTH(" + col + ")=OCTET_LENGTH(" + val + ")"
		}
	} else if s.mode != "" {
		dialect.CompareText = func(col, val string) string {
			return "pg_catalog.convert_to(" + col + ",'UTF8')=pg_catalog.convert_to(" + val + ",'UTF8')"
		}
	}
	var statements []string
	budget := 0
	for _, edit := range edits {
		sql, err := dialect.Statement(t, scope, edit)
		if err != nil {
			return out, err
		}
		budget += len(sql)
		if budget > 8<<20 {
			return out, contract.ErrDataEditLimit
		}
		statements = append(statements, sql)
	}
	if !s.Alive() {
		return out, contract.ErrRevoked
	}
	if s.desc.Kind == connections.Xugu || s.desc.Kind == connections.Vastbase {
		return s.nativeBatch(ctx, tx, edits, statements)
	}
	return agentbridge.ExecuteGridTransaction(ctx, tx, edits, statements, s.timeout, s.Alive)
}

// Xugu and Vastbase have execute_transaction but no manual transaction RPC. The agent
// returns only a total after commit. Guard each mutation in the database so
// a stale row rolls back earlier changes before the next statement runs.
func (s *Session) nativeBatch(ctx context.Context, tx *agentbridge.Session, edits []contract.DataEdit, statements []string) (*contract.DataEditResult, error) {
	out := &contract.DataEditResult{RefreshRequired: true}
	for i, stmt := range statements {
		if s.desc.Kind == connections.Vastbase {
			statements[i] = "DO $nya$ DECLARE affected bigint; BEGIN " + stmt + "; GET DIAGNOSTICS affected = ROW_COUNT; IF affected <> 1 THEN RAISE EXCEPTION USING ERRCODE = 'N9001'; END IF; END; $nya$"
			continue
		}
		statements[i] = "BEGIN " + stmt + "; IF SQL%ROWCOUNT <> 1 THEN ROLLBACK; RAISE_APPLICATION_ERROR(-20961,'NyaDB row conflict'); END IF; END;"
	}
	if s.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(s.timeout)*time.Second)
		defer cancel()
	}
	receipt, err := tx.Call(ctx, "execute_transaction", map[string]any{"statements": statements})
	raw, _ := json.Marshal(receipt)
	out.NativeJSON = string(raw)
	remote := receipt.RemoteError
	if !receipt.Dispatched || remote != nil && remote.OperationOutcome == "not_started" {
		return out, err
	}
	if receipt.ExecutorAcknowledged && remote != nil && remote.Category == "sql" {
		if s.desc.Kind == connections.Xugu && remote.VendorCode != nil && *remote.VendorCode == 20961 || s.desc.Kind == connections.Vastbase && remote.SQLState == "N9001" {
			return out, contract.ErrDataConflict
		}
	}
	q, decodeErr := agentbridge.DecodeQuery(receipt, nil)
	if decodeErr != nil || len(q.SQL.Sets) != 1 || q.SQL.Truncated || len(q.SQL.Sets[0].Columns) != 0 || len(q.SQL.Sets[0].Rows) != 0 {
		out.CommitUncertain = true
		return out, errors.Join(contract.ErrDataCommitUncertain, err, decodeErr)
	}
	out.Applied, out.CommitConfirmed = len(edits), true
	for _, edit := range edits {
		out.Outcomes = append(out.Outcomes, contract.DataEditOutcome{Kind: edit.Kind, Original: edit.Original})
	}
	return out, nil
}
