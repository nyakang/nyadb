package iris

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataEdits() contract.DataEdits {
	return contract.DataEdits{NativeReceipts: true, Saver: s.save}
}

// IRIS 2026.3 reports IS_IDENTITY and AUTO_INCREMENT but lacks IS_ROWID.
// The DBX agent probes these together and can omit the identity marker.
func (s *Session) editScope(ctx context.Context, t *contract.TableStructure) (string, error) {
	if t.Object.Kind != "table" || !safeName.MatchString(t.Name) || !safeName.MatchString(t.Object.Schema) {
		return "", nil
	}
	primary := false
	for _, c := range t.Columns {
		if !safeName.MatchString(c.Name) || c.Generated {
			return "", nil
		}
		if c.Key == "PRI" && !c.Nullable {
			primary = true
		}
		switch strings.ToUpper(c.DataType) {
		case "INTEGER", "SMALLINT", "BIGINT", "BIT":
		case "VARCHAR":
			if c.CharacterMaxLength == nil || *c.CharacterMaxLength < 1 || *c.CharacterMaxLength > 1024 {
				return "", nil
			}
		case "DECIMAL", "NUMERIC":
			if c.NumericPrecision == nil || c.NumericScale == nil || *c.NumericPrecision < 1 || *c.NumericPrecision > 18 || *c.NumericScale < 0 || *c.NumericScale > *c.NumericPrecision {
				return "", nil
			}
		default:
			return "", nil
		}
	}
	if !primary {
		return "", nil
	}
	set, err := s.dataQuery(ctx, `SELECT COLUMN_NAME,IS_IDENTITY,AUTO_INCREMENT,IS_GENERATED,IS_UPDATABLE
 FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA=`+literal(t.Object.Schema)+" AND TABLE_NAME="+literal(t.Name)+" ORDER BY ORDINAL_POSITION", len(t.Columns))
	if err != nil {
		return "", err
	}
	if len(set.Rows) != len(t.Columns) || len(set.Columns) != 5 {
		return "", agentbridge.ErrProtocol
	}
	writable := true
	for i, row := range set.Rows {
		if row[0].Text != t.Columns[i].Name {
			return "", agentbridge.ErrProtocol
		}
		if row[1].Text == "YES" || row[2].Text == "YES" {
			t.Columns[i].Generated = true
			t.Columns[i].Extra = "identity"
		}
		if row[1].Text != "NO" || row[2].Text != "NO" || row[3].Text != "NO" || row[4].Text != "YES" {
			writable = false
		}
	}
	if !writable {
		return "", nil
	}
	raw, err := json.Marshal([]any{s.metadata.ID(), t.Object, t.Columns, set.Rows})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

var exactDecimal = regexp.MustCompile(`^[+-]?[0-9]+(\.[0-9]+)?$`)

func typedLiteral(c contract.StructureColumn, v contract.DataValue) (string, error) {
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
		if strings.EqualFold(c.DataType, "bit") {
			if v.Text == "0" || v.Text == "1" {
				return v.Text, nil
			}
			return "", connections.ErrInvalid
		}
		bits := map[string]int{"SMALLINT": 16, "INTEGER": 32, "BIGINT": 64}[strings.ToUpper(c.DataType)]
		if n, err := strconv.ParseInt(v.Text, 10, bits); bits > 0 && err == nil {
			return strconv.FormatInt(n, 10), nil
		}
	case contract.Decimal:
		if !exactDecimal.MatchString(v.Text) {
			return "", connections.ErrInvalid
		}
		whole, frac, _ := strings.Cut(strings.TrimLeft(v.Text, "+-"), ".")
		whole = strings.TrimLeft(whole, "0")
		if int64(len(whole)) > *c.NumericPrecision-*c.NumericScale || int64(len(frac)) > *c.NumericScale {
			return "", connections.ErrInvalid
		}
		if whole == "" {
			whole = "0"
		}
		if strings.HasPrefix(v.Text, "-") {
			whole = "-" + whole
		}
		if frac != "" {
			whole += "." + frac
		}
		return whole, nil
	case contract.Text:
		if int64(len(utf16.Encode([]rune(v.Text)))) <= *c.CharacterMaxLength {
			return literal(v.Text), nil
		}
	}
	return "", connections.ErrInvalid
}

func editSQL(t *contract.TableStructure, scope string, e contract.DataEdit) (string, error) {
	dialect := agentbridge.GridMutation{Ident: func(name string) string { return name }, Target: func(o contract.ObjectRef) string { return o.Schema + "." + o.Name }, Value: typedLiteral,
		// The default IRIS SQL collation can ignore case and trailing spaces.
		CompareText: func(col, val string) string { return "%EXACT(" + col + ")=%EXACT(" + val + ")" },
	}
	sql, err := dialect.Statement(t, scope, e)
	if err == agentbridge.ErrRequest {
		return "", connections.ErrInvalid
	}
	return sql, err
}

func (s *Session) save(ctx context.Context, id int64, schema, name string, edits []contract.DataEdit) (out *contract.DataEditResult, err error) {
	out = &contract.DataEditResult{RefreshRequired: true}
	if len(edits) == 0 || len(edits) > 500 {
		return out, contract.ErrDataEditLimit
	}
	o, err := s.dataObject(ctx, id, schema, name, contract.ObjectRef{})
	if err != nil {
		return out, err
	}
	t, err := s.columns(ctx, o)
	if err != nil {
		return out, err
	}
	for i, c := range t.Columns {
		t.Columns[i].ValueKind = gridKind(c.DataType)
	}
	scope, err := s.editScope(ctx, t)
	if err != nil {
		return out, err
	}
	if scope == "" {
		return out, contract.ErrDataReadOnly
	}
	var statements []string
	budget := 0
	for _, e := range edits {
		sql, err := editSQL(t, scope, e)
		if err != nil {
			return out, err
		}
		budget += len(sql)
		if budget > 8<<20 {
			return out, contract.ErrDataEditLimit
		}
		statements = append(statements, sql)
	}
	// Each batch owns a fresh physical connection. Never put a failed
	// transaction back into the metadata session or a document pool.
	s.editMu.Lock()
	params := s.editParams
	s.editMu.Unlock()
	if params == nil || !s.Alive() {
		return out, contract.ErrRevoked
	}
	open, cancel := context.WithTimeout(ctx, s.connectTimeout)
	tx, _, err := s.runtime.Client.OpenSession(open, params)
	cancel()
	if err != nil {
		return out, err
	}
	defer tx.Close()
	return agentbridge.ExecuteGridTransaction(ctx, tx, edits, statements, s.timeout, s.Alive)
}
