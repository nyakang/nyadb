package engines

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func igniteString(typ string) bool { return typ == "VARCHAR" || typ == "STRING" }

func igniteEditable(t contract.Table) bool {
	if t.Object.Kind != "table" || len(t.Key) == 0 {
		return false
	}
	for _, f := range t.Columns {
		switch f.DatabaseType {
		case "INTEGER", "BIGINT", "INT32", "INT64", "VARCHAR", "STRING":
		default:
			return false
		}
	}
	return true
}

func igniteValue(f contract.Field, v contract.Cell) bool {
	if v.Truncated {
		return false
	}
	if v.Kind == contract.Null {
		return f.Nullable && !f.Primary
	}
	if igniteString(f.DatabaseType) {
		return v.Kind == contract.Text && len(v.Text) <= 1<<20 && utf8.ValidString(v.Text)
	}
	bits := 64
	if f.DatabaseType == "INTEGER" || f.DatabaseType == "INT32" {
		bits = 32
	}
	_, err := strconv.ParseInt(v.Text, 10, bits)
	return err == nil && v.Kind == contract.Integer
}

// Both thin protocols execute each DML statement in its own implicit
// transaction. Compare the complete original row in that same statement.
// Never emulate an atomic batch or retry a write after dispatch.
func (s *Session) saveIgnite(ctx context.Context, o contract.ObjectRef, request contract.DataEdit, e contract.Edit) (*contract.DataEditResult, error) {
	ctx, done := s.requestContext(ctx)
	defer done()
	if request.GraphEndpoints != nil {
		return nil, contract.ErrUnsupported
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	t, err := s.structure(ctx, conn, o)
	if err != nil {
		return nil, err
	}
	if !t.Editable || t.Object != o {
		return nil, contract.ErrDataReadOnly
	}
	var names, marks, sets, where []string
	var args []any
	for _, f := range t.Columns {
		v, ok := e.Values[f.Name]
		if !ok {
			if e.Kind == "insert" && f.Primary {
				return nil, connections.ErrInvalid
			}
			continue
		}
		if !igniteValue(f, v) || f.Primary && e.Kind != "insert" {
			return nil, contract.ErrUnsupported
		}
		names = append(names, quote(f.Name))
		marks = append(marks, "?")
		sets = append(sets, quote(f.Name)+"=?")
		args = append(args, parameter(v))
	}
	if len(names) != len(e.Values) {
		return nil, connections.ErrInvalid
	}
	var stmt string
	switch e.Kind {
	case "insert":
		if request.Original != nil || len(names) == 0 {
			return nil, connections.ErrInvalid
		}
		stmt = "INSERT INTO " + qualified(o) + " (" + strings.Join(names, ",") + ") VALUES (" + strings.Join(marks, ",") + ")"
	case "update", "delete":
		if request.Original == nil || len(e.Original) != len(t.Columns) || validateDataRef(t, request.Original.Ref) != nil || len(request.Original.Columns) != len(t.Columns) {
			return nil, connections.ErrInvalid
		}
		for i, f := range t.Columns {
			v := e.Original[i]
			if f.Name != request.Original.Columns[i] || !igniteValue(f, v) {
				return nil, connections.ErrInvalid
			}
			if f.Primary {
				k := slices.Index(t.Key, f.Name)
				if k < 0 || !sameCell(v, e.Identity.Values[k]) {
					return nil, connections.ErrInvalid
				}
			}
			if v.Kind == contract.Null {
				where = append(where, quote(f.Name)+" IS NULL")
			} else {
				where = append(where, quote(f.Name)+"=?")
				args = append(args, parameter(v))
			}
		}
		if e.Kind == "delete" && len(names) == 0 {
			stmt = "DELETE FROM " + qualified(o)
		} else if e.Kind == "update" && len(sets) > 0 {
			stmt = "UPDATE " + qualified(o) + " SET " + strings.Join(sets, ",")
		} else {
			return nil, connections.ErrInvalid
		}
		stmt += " WHERE " + strings.Join(where, " AND ")
	default:
		return nil, contract.ErrUnsupported
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	uncertain := func(err error) (*contract.DataEditResult, error) {
		return &contract.DataEditResult{CommitUncertain: true, Incomplete: true}, errors.Join(contract.ErrDataCommitUncertain, err)
	}
	r, err := conn.ExecContext(ctx, stmt, args...)
	if err != nil {
		return uncertain(err)
	}
	n, err := r.RowsAffected()
	if err != nil || n < 0 || n > 1 {
		return uncertain(err)
	}
	if n == 0 {
		return nil, ErrConflict
	}
	// A fresh page reflects actual server values, including defaults. Do not
	// fabricate a returned row or claim that read-back verification occurred.
	return &contract.DataEditResult{Applied: 1, CommitConfirmed: true, RefreshRequired: true, Outcomes: []contract.DataEditOutcome{{Kind: e.Kind, Original: request.Original}}}, nil
}
