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
	if id != s.id || !ordinaryName.MatchString(schema) || !ordinaryName.MatchString(name) {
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
	writer := &Session{id: s.id, catalog: s.catalog, owner: s.owner, desc: s.desc, metadata: tx, timeout: s.timeout}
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
	scope, err := writer.editScope(ctx, t)
	if err != nil {
		return out, err
	}
	if scope == "" {
		return out, contract.ErrDataReadOnly
	}
	dialect := agentbridge.GridMutation{Ident: quote, Target: func(o contract.ObjectRef) string { return quote(o.Schema) + "." + quote(o.Name) }, Value: s.editValue,
		CompareText: func(col, val string) string { return "RAWTOHEX(" + col + ")=RAWTOHEX(" + val + ")" }}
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
	if s.desc.Kind == connections.Xugu {
		return s.xuguBatch(ctx, tx, edits, statements)
	}
	return agentbridge.ExecuteGridTransaction(ctx, tx, edits, statements, s.timeout, s.Alive)
}

// Xugu has execute_transaction but no manual transaction RPC. The agent
// returns only a total after commit. Guard each mutation in the database so
// a stale row rolls back earlier changes before the next statement runs.
func (s *Session) xuguBatch(ctx context.Context, tx *agentbridge.Session, edits []contract.DataEdit, statements []string) (*contract.DataEditResult, error) {
	out := &contract.DataEditResult{RefreshRequired: true}
	for i, stmt := range statements {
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
	if receipt.ExecutorAcknowledged && remote != nil && remote.Category == "sql" && remote.VendorCode != nil && *remote.VendorCode == 20961 {
		return out, contract.ErrDataConflict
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
