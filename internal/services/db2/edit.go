package db2

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataEdits() contract.DataEdits {
	return contract.DataEdits{NativeReceipts: true, Saver: s.save}
}

// Require an enforced primary key and a complete, lossless original row.
// The JDBC metadata does not identify generated columns or FOR BIT DATA.
func (s *Session) editScope(ctx context.Context, t *contract.TableStructure) (string, error) {
	if t.Object.Kind != "table" {
		return "", nil
	}
	primary := false
	for _, c := range t.Columns {
		if c.Key == "PRI" && !c.Nullable {
			primary = true
		}
		base, _, _ := strings.Cut(c.DataType, "(")
		switch base {
		case "INTEGER", "BIGINT", "SMALLINT":
		case "VARCHAR":
			if c.CharacterMaxLength == nil || *c.CharacterMaxLength < 1 || *c.CharacterMaxLength > 1024 {
				return "", nil
			}
		case "DECIMAL", "NUMERIC":
			if c.NumericPrecision == nil || c.NumericScale == nil || *c.NumericPrecision < 1 || *c.NumericPrecision > 31 || *c.NumericScale < 0 || *c.NumericScale > *c.NumericPrecision {
				return "", nil
			}
		default:
			return "", nil
		}
	}
	if !primary {
		return "", nil
	}
	set, err := s.dataQuery(ctx, `SELECT CHAR(T.CREATE_TIME), CHAR(T.ALTER_TIME) FROM SYSCAT.TABLES T
WHERE T.TYPE='T' AND T.TABSCHEMA=`+literal(t.Object.Schema)+` AND T.TABNAME=`+literal(t.Object.Name)+`
AND EXISTS (SELECT 1 FROM SYSCAT.TABCONST K WHERE K.TABSCHEMA=T.TABSCHEMA AND K.TABNAME=T.TABNAME AND K.TYPE='P' AND K.ENFORCED='Y')
AND NOT EXISTS (SELECT 1 FROM SYSCAT.COLUMNS C WHERE C.TABSCHEMA=T.TABSCHEMA AND C.TABNAME=T.TABNAME
 AND (C.GENERATED<>' ' OR C.IDENTITY='Y' OR C.HIDDEN<>' ' OR (C.TYPENAME='VARCHAR' AND C.CODEPAGE<>1208)))`, 1)
	if err != nil || len(set.Rows) == 0 {
		return "", err
	}
	if len(set.Columns) != 2 {
		return "", agentbridge.ErrProtocol
	}
	raw, err := json.Marshal([]any{s.metadata.ID(), t.Object, t.Columns, set.Rows[0]})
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
		bits := map[string]int{"SMALLINT": 16, "INTEGER": 32, "BIGINT": 64}[c.DataType]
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
		if int64(len(v.Text)) <= *c.CharacterMaxLength {
			return literal(v.Text), nil
		}
	}
	return "", connections.ErrInvalid
}

func editSQL(t *contract.TableStructure, scope string, e contract.DataEdit) (string, error) {
	if e.GraphEndpoints != nil || e.Kind != "insert" && e.Kind != "update" && e.Kind != "delete" || e.Kind == "insert" && e.Original != nil || e.Kind == "delete" && len(e.Values) != 0 {
		return "", connections.ErrInvalid
	}
	var names, values, changes, conditions []string
	if e.Kind != "insert" {
		if e.Original == nil || scope == "" || !reflect.DeepEqual(agentbridge.OriginalGridRow(t, scope, e.Original.Original), e.Original) {
			return "", connections.ErrInvalid
		}
		for i, c := range t.Columns {
			v := e.Original.Original[i]
			col := ident(c.Name)
			if v.Kind == contract.Null {
				conditions = append(conditions, col+" IS NULL")
				continue
			}
			val, err := typedLiteral(c, contract.DataValue{Kind: v.Kind, Text: v.Text})
			if err != nil {
				return "", err
			}
			// Normal Db2 VARCHAR comparisons pad trailing blanks.
			if c.ValueKind == contract.Text {
				conditions = append(conditions, "HEX("+col+")=HEX("+val+")")
			} else {
				conditions = append(conditions, col+"="+val)
			}
		}
	}
	for _, c := range t.Columns {
		v, ok := e.Values[c.Name]
		if !ok {
			continue
		}
		if e.Kind == "update" && c.Key == "PRI" {
			return "", contract.ErrDataReadOnly
		}
		value, err := typedLiteral(c, v)
		if err != nil {
			return "", err
		}
		col := ident(c.Name)
		names = append(names, col)
		values = append(values, value)
		changes = append(changes, col+"="+value)
	}
	if len(names) != len(e.Values) || len(names) == 0 && e.Kind != "delete" {
		return "", connections.ErrInvalid
	}
	table := qualified(t.Object)
	switch e.Kind {
	case "insert":
		return "INSERT INTO " + table + " (" + strings.Join(names, ",") + ") VALUES (" + strings.Join(values, ",") + ")", nil
	case "update":
		return "UPDATE " + table + " SET " + strings.Join(changes, ",") + " WHERE " + strings.Join(conditions, " AND "), nil
	default:
		return "DELETE FROM " + table + " WHERE " + strings.Join(conditions, " AND "), nil
	}
}

func (s *Session) save(ctx context.Context, id int64, schema, name string, edits []contract.DataEdit) (out *contract.DataEditResult, err error) {
	out = &contract.DataEditResult{RefreshRequired: true}
	if len(edits) == 0 || len(edits) > 500 {
		return out, contract.ErrDataEditLimit
	}
	t, err := s.dataMetadata(ctx, id, schema, name)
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
