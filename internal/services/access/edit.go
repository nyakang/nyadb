package access

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataEdits() contract.DataEdits {
	return contract.DataEdits{Saver: s.save, NativeReceipts: true}
}

func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// JDBC maps AutoNumber and Long Integer to the same type. Only allow
// regular Jet LONG and TEXT fields verified against UCanAccess metadata.
// Fresh COUNTER columns can appear as LONG until the file is reopened.
// The driver installs its automatic numbering triggers immediately.
func (s *Session) editScope(ctx context.Context, t *contract.TableStructure) (string, error) {
	if t.Object.Kind != "table" {
		return "", nil
	}
	primary := false
	for _, c := range t.Columns {
		if !validIdentifier(c.Name) || c.ValueKind != contract.Integer && c.ValueKind != contract.Text {
			return "", nil
		}
		if c.Key == "PRI" && !c.Nullable {
			primary = true
		}
	}
	if !primary {
		return "", nil
	}
	set, err := s.selectRows(ctx, `SELECT C.COLUMN_NAME,C.ORIGINAL_TYPE,C.IS_GENERATEDCOLUMN
 FROM UCA_METADATA.COLUMNS C INNER JOIN UCA_METADATA.TABLES T ON C.TABLE_ID=T.TABLE_ID
 WHERE T.TABLE_NAME=`+literal(t.Name)+`
 AND NOT EXISTS (SELECT 1 FROM INFORMATION_SCHEMA.TRIGGERS G
 WHERE G.EVENT_OBJECT_TABLE=T.ESCAPED_TABLE_NAME AND G.TRIGGER_NAME LIKE '%AUTONUMBER%')
 ORDER BY C.COLUMN_ID`, len(t.Columns))
	if err != nil {
		return "", err
	}
	if len(set.Columns) != 3 || len(set.Rows) != len(t.Columns) {
		return "", nil
	}
	for i, c := range t.Columns {
		r := set.Rows[i]
		if r[0].Text != c.Name || r[2].Text != "NO" {
			return "", nil
		}
		switch r[1].Text {
		case "LONG":
			if c.DataType != "INTEGER" {
				return "", nil
			}
		case "TEXT":
			if c.DataType != "VARCHAR" || c.CharacterMaxLength == nil || *c.CharacterMaxLength > 255 {
				return "", nil
			}
		default:
			return "", nil
		}
	}
	raw, err := json.Marshal([]any{s.metadata.ID(), t.Object, t.Columns, set.Rows})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func valueSQL(c contract.StructureColumn, v contract.DataValue) (string, error) {
	if v.Binary || v.Default || len(v.Bytes) > 0 || len(v.Text) > 1024 || !utf8.ValidString(v.Text) || strings.ContainsRune(v.Text, 0) {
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
		if n, err := strconv.ParseInt(v.Text, 10, 32); err == nil {
			return strconv.FormatInt(n, 10), nil
		}
	case contract.Text:
		if int64(len(utf16.Encode([]rune(v.Text)))) <= *c.CharacterMaxLength {
			return literal(v.Text), nil
		}
	}
	return "", connections.ErrInvalid
}

func statement(t *contract.TableStructure, scope string, e contract.DataEdit) (string, error) {
	if e.GraphEndpoints != nil || e.Kind != "insert" && e.Kind != "update" && e.Kind != "delete" || e.Kind == "insert" && e.Original != nil || e.Kind == "delete" && len(e.Values) > 0 {
		return "", connections.ErrInvalid
	}
	var names, values, changes, where []string
	if e.Kind != "insert" {
		if e.Original == nil || !reflect.DeepEqual(agentbridge.OriginalGridRow(t, scope, e.Original.Original), e.Original) {
			return "", connections.ErrInvalid
		}
		for i, c := range t.Columns {
			v := e.Original.Original[i]
			col := bracket(c.Name)
			if v.Kind == contract.Null {
				where = append(where, col+" IS NULL")
				continue
			}
			val, err := valueSQL(c, contract.DataValue{Kind: v.Kind, Text: v.Text})
			if err != nil {
				return "", err
			}
			if v.Kind == contract.Text {
				// Binary comparison detects case-only and trailing blank changes.
				where = append(where, "StrComp("+col+","+val+",0)=0")
			} else {
				where = append(where, col+"="+val)
			}
		}
	}
	for _, c := range t.Columns {
		v, ok := e.Values[c.Name]
		if !ok {
			continue
		}
		if c.Key == "PRI" && e.Kind == "update" {
			return "", contract.ErrDataReadOnly
		}
		val, err := valueSQL(c, v)
		if err != nil {
			return "", err
		}
		name := bracket(c.Name)
		names = append(names, name)
		values = append(values, val)
		changes = append(changes, name+"="+val)
	}
	if len(names) != len(e.Values) || len(names) == 0 && e.Kind != "delete" {
		return "", connections.ErrInvalid
	}
	table := bracket(t.Name)
	switch e.Kind {
	case "insert":
		return "INSERT INTO " + table + " (" + strings.Join(names, ",") + ") VALUES (" + strings.Join(values, ",") + ")", nil
	case "update":
		return "UPDATE " + table + " SET " + strings.Join(changes, ",") + " WHERE " + strings.Join(where, " AND "), nil
	default:
		return "DELETE FROM " + table + " WHERE " + strings.Join(where, " AND "), nil
	}
}

func (s *Session) save(ctx context.Context, id int64, catalog, name string, edits []contract.DataEdit) (*contract.DataEditResult, error) {
	out := &contract.DataEditResult{RefreshRequired: true}
	if len(edits) == 0 || len(edits) > 500 {
		return out, contract.ErrDataEditLimit
	}
	t, err := s.structure(ctx, id, catalog, name)
	if err != nil {
		return out, err
	}
	for i, c := range t.Columns {
		t.Columns[i].ValueKind = columnKind(c)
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
		query, err := statement(t, scope, e)
		if err != nil {
			return out, err
		}
		budget += len(query)
		if budget > 8<<20 {
			return out, contract.ErrDataEditLimit
		}
		statements = append(statements, query)
	}
	alive := func() bool { return s.Alive() && s.sameFile() }
	s.editMu.Lock()
	params := s.editParams
	s.editMu.Unlock()
	if params == nil || !alive() {
		return out, contract.ErrRevoked
	}
	open, cancel := context.WithTimeout(ctx, s.connectTimeout)
	tx, _, err := s.runtime.Client.OpenSession(open, params)
	cancel()
	if err != nil {
		return out, err
	}
	defer tx.Close()
	return agentbridge.ExecuteGridTransaction(ctx, tx, edits, statements, s.timeout, alive)
}
