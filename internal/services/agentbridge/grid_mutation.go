package agentbridge

import (
	"reflect"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// GridMutation formats SQL for a table whose identity, keys, columns and
// edit policy have already been validated against the owning database.
type GridMutation struct {
	Ident       func(string) string
	Target      func(contract.ObjectRef) string
	Value       func(contract.StructureColumn, contract.DataValue) (string, error)
	CompareText func(column, value string) string
	// Guard is an optional adapter-generated condition that must still hold
	// at statement execution, including for inserts.
	Guard string
}

// Statement preserves the complete original row predicate for updates and deletes.
func (d GridMutation) Statement(t *contract.TableStructure, scope string, e contract.DataEdit) (string, error) {
	if t == nil || scope == "" || d.Ident == nil || d.Target == nil || d.Value == nil || d.CompareText == nil || e.GraphEndpoints != nil || e.Kind != "insert" && e.Kind != "update" && e.Kind != "delete" || e.Kind == "insert" && e.Original != nil || e.Kind == "delete" && len(e.Values) != 0 {
		return "", ErrRequest
	}
	var names, values, changes, conditions []string
	if e.Kind != "insert" {
		if e.Original == nil || !reflect.DeepEqual(OriginalGridRow(t, scope, e.Original.Original), e.Original) {
			return "", ErrRequest
		}
		for i, c := range t.Columns {
			v := e.Original.Original[i]
			col := d.Ident(c.Name)
			if v.Kind == contract.Null {
				conditions = append(conditions, col+" IS NULL")
				continue
			}
			val, err := d.Value(c, contract.DataValue{Kind: v.Kind, Text: v.Text})
			if err != nil {
				return "", err
			}

			if c.ValueKind == contract.Text {
				conditions = append(conditions, d.CompareText(col, val))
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
		value, err := d.Value(c, v)
		if err != nil {
			return "", err
		}
		col := d.Ident(c.Name)
		names = append(names, col)
		values = append(values, value)
		changes = append(changes, col+"="+value)
	}
	if len(names) != len(e.Values) || len(names) == 0 && e.Kind != "delete" {
		return "", ErrRequest
	}
	table := d.Target(t.Object)
	if d.Guard != "" {
		if e.Kind == "insert" {
			return "INSERT INTO " + table + " (" + strings.Join(names, ",") + ") SELECT " + strings.Join(values, ",") + " WHERE " + d.Guard, nil
		}
		conditions = append(conditions, d.Guard)
	}
	switch e.Kind {
	case "insert":
		return "INSERT INTO " + table + " (" + strings.Join(names, ",") + ") VALUES (" + strings.Join(values, ",") + ")", nil
	case "update":
		return "UPDATE " + table + " SET " + strings.Join(changes, ",") + " WHERE " + strings.Join(conditions, " AND "), nil
	default:
		return "DELETE FROM " + table + " WHERE " + strings.Join(conditions, " AND "), nil
	}
}
