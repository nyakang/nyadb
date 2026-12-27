package questdb

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// ReserveDataDocument binds the original qualified object before any write.
// QuestDB writes are synchronous PostgreSQL statements. The lease is still
// explicit so a closed document cannot settle a late UI request.
func (s *Session) ReserveDataDocument(o contract.ObjectRef) (contract.DataDocumentLease, error) {
	if err := s.checkObject(o); err != nil {
		return nil, err
	}
	if !strings.EqualFold(o.Kind, "TABLE") {
		return nil, contract.ErrUnsupported
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, contract.ErrRevoked
	}
	ctx, cancel := context.WithCancel(s.ctx)
	return &dataLease{session: s, object: o, ctx: ctx, cancel: cancel, done: make(chan struct{})}, nil
}

type dataLease struct {
	session *Session
	object  contract.ObjectRef
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	closed  bool
	done    chan struct{}
	work    sync.WaitGroup
}

func (l *dataLease) Runtime() contract.DataRuntime {
	r := l.session.DataRuntime()
	r.ReserveDocument = nil
	r.Saver = func(ctx context.Context, id int64, database, table string, edits []contract.DataEdit) (*contract.DataEditResult, error) {
		if id != l.object.ProfileID || database != l.object.Catalog || table != l.object.Name {
			return nil, connections.ErrInvalid
		}
		if err := l.session.checkObject(l.object); err != nil {
			return nil, err
		}
		child, done, err := l.request(ctx)
		if err != nil {
			return nil, err
		}
		defer done()
		return l.session.save(child, id, database, table, edits)
	}
	return r
}

func (l *dataLease) request(ctx context.Context) (context.Context, func(), error) {
	if ctx == nil {
		return nil, nil, connections.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil, nil, contract.ErrRevoked
	}
	l.work.Add(1)
	l.mu.Unlock()
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(l.ctx, cancel)
	return child, func() {
		stop()
		cancel()
		l.work.Done()
	}, nil
}

func (l *dataLease) Close() error {
	l.mu.Lock()
	if l.closed {
		done := l.done
		l.mu.Unlock()
		<-done
		return nil
	}
	l.closed = true
	l.cancel()
	l.mu.Unlock()
	l.work.Wait()
	close(l.done)
	return nil
}

func questValue(col contract.StructureColumn, v contract.DataValue) (any, error) {
	if v.Default {
		return nil, contract.ErrUnsupported
	}
	if v.Null || v.Kind == contract.Null {
		if !col.Nullable {
			return nil, connections.ErrInvalid
		}
		return nil, nil
	}
	if len(v.Text) > contract.DataEditMaxBytes || !utf8.ValidString(v.Text) {
		return nil, contract.ErrDataEditLimit
	}
	if v.Binary || v.Kind == contract.Binary {
		if col.ValueKind != contract.Binary {
			return nil, connections.ErrInvalid
		}
		return append([]byte(nil), v.Bytes...), nil
	}
	switch col.ValueKind {
	case contract.Integer:
		value, err := strconv.ParseInt(v.Text, 10, 64)
		if err != nil {
			return nil, connections.ErrInvalid
		}
		return value, nil
	case contract.Floating, contract.Decimal:
		value, err := strconv.ParseFloat(v.Text, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, connections.ErrInvalid
		}
		return value, nil
	case contract.Boolean:
		value, err := strconv.ParseBool(v.Text)
		if err != nil {
			return nil, connections.ErrInvalid
		}
		return value, nil
	case contract.DateTime:
		value, err := time.Parse(time.RFC3339Nano, v.Text)
		if err != nil {
			value, err = time.Parse("2006-01-02 15:04:05.999999999", v.Text)
		}
		if err != nil {
			value, err = time.Parse(time.DateTime, v.Text)
		}
		if err != nil {
			return nil, connections.ErrInvalid
		}
		return value, nil
	default:
		return v.Text, nil
	}
}

func questDataCell(v contract.DataValue) contract.Cell {
	if v.Null || v.Kind == contract.Null {
		return contract.Cell{Kind: contract.Null}
	}
	cell := contract.Cell{Kind: v.Kind, Text: v.Text, Bytes: append([]byte(nil), v.Bytes...)}
	if v.Binary || v.Kind == contract.Binary {
		cell.Kind = contract.Binary
	}
	return cell
}

func questSavedSnapshot(object contract.ObjectRef, database, table string, columns []string, cells []contract.Cell) *contract.RowSnapshot {
	ownedColumns := append([]string(nil), columns...)
	ownedCells := make([]contract.Cell, len(cells))
	values := make([][]byte, len(cells))
	for i, cell := range cells {
		ownedCells[i] = cell.Clone()
		if cell.Kind == contract.Binary {
			values[i] = append([]byte(nil), cell.Bytes...)
		} else if cell.Kind != contract.Null {
			values[i] = []byte(cell.Text)
		}
	}
	return &contract.RowSnapshot{
		Mode:     "values",
		Original: ownedCells,
		Columns:  ownedColumns,
		Ref:      contract.RowRef{Object: object, Database: database, Table: table, Columns: ownedColumns, Values: values, TypedValues: cloneQuestCells(ownedCells)},
	}
}

func cloneQuestCells(cells []contract.Cell) []contract.Cell {
	cloned := make([]contract.Cell, len(cells))
	for i, cell := range cells {
		cloned[i] = cell.Clone()
	}
	return cloned
}

func questPreviews(cells []contract.Cell) []contract.DataCell {
	previews := make([]contract.DataCell, len(cells))
	for i := range cells {
		cell := cells[i].Clone()
		previews[i] = contract.DataCell{Value: &cell, Text: cell.Display(), Null: cell.Kind == contract.Null, Truncated: cell.Truncated}
	}
	return previews
}

func questSnapshotWhere(t *contract.TableStructure, snapshot *contract.RowSnapshot, args *[]any) (string, error) {
	if snapshot == nil || len(snapshot.Original) != len(t.Columns) {
		return "", connections.ErrInvalid
	}
	conditions := make([]string, 0, len(t.Columns))
	for i, col := range t.Columns {
		cell := snapshot.Original[i]
		if cell.Truncated {
			return "", connections.ErrInvalid
		}
		if cell.Kind == contract.Null {
			conditions = append(conditions, quote(col.Name)+" IS NULL")
			continue
		}
		value, err := questValue(col, contract.DataValue{Kind: cell.Kind, Text: cell.Text, Bytes: cell.Bytes, Binary: cell.Kind == contract.Binary})
		if err != nil {
			return "", err
		}
		*args = append(*args, value)
		conditions = append(conditions, quote(col.Name)+" = $"+strconv.Itoa(len(*args)))
	}
	if len(conditions) == 0 {
		return "", connections.ErrInvalid
	}
	return strings.Join(conditions, " AND "), nil
}

func (s *Session) save(ctx context.Context, id int64, database, table string, edits []contract.DataEdit) (*contract.DataEditResult, error) {
	// QuestDB 8.2.3 acknowledges INSERT and UPDATE individually. UPDATE is
	// non-transactional even when wrapped in BEGIN/ROLLBACK, so accepting a
	// batch would leave an unreported prefix if a later edit failed.
	if len(edits) != 1 {
		return nil, contract.ErrUnsupported
	}
	if s.profile.QuestDBOptions.ReadOnly {
		return nil, contract.ErrUnsupported
	}
	t, err := s.resolve(ctx, id, database, table, contract.ObjectRef{ProfileID: id, Catalog: database, Kind: "TABLE", Name: table})
	if err != nil {
		return nil, err
	}
	result := &contract.DataEditResult{RefreshRequired: true, CommitConfirmed: true}
	edit := edits[0]
	var savedColumns []string
	var savedCells []contract.Cell
	err = s.withConnection(ctx, func(child context.Context, c *pgx.Conn) error {
		args := make([]any, 0, len(t.Columns)+len(edit.Values))
		var query string
		switch edit.Kind {
		case "insert":
			if len(edit.Values) == 0 {
				return connections.ErrInvalid
			}
			names, values := make([]string, 0, len(edit.Values)), make([]string, 0, len(edit.Values))
			for _, col := range t.Columns {
				v, ok := edit.Values[col.Name]
				if !ok || v.Default {
					continue
				}
				arg, e := questValue(col, v)
				if e != nil {
					return e
				}
				args = append(args, arg)
				names = append(names, quote(col.Name))
				values = append(values, "$"+strconv.Itoa(len(args)))
				savedColumns = append(savedColumns, col.Name)
				savedCells = append(savedCells, questDataCell(v))
			}
			if len(names) == 0 {
				return connections.ErrInvalid
			}
			query = "INSERT INTO " + quote(t.Name) + " (" + strings.Join(names, ",") + ") VALUES (" + strings.Join(values, ",") + ")"
		case "update":
			if len(edit.Values) == 0 {
				return connections.ErrInvalid
			}
			assignments := make([]string, 0, len(edit.Values))
			for _, col := range t.Columns {
				v, ok := edit.Values[col.Name]
				if !ok {
					continue
				}
				arg, e := questValue(col, v)
				if e != nil {
					return e
				}
				args = append(args, arg)
				assignments = append(assignments, quote(col.Name)+"=$"+strconv.Itoa(len(args)))
			}
			if len(assignments) == 0 {
				return connections.ErrInvalid
			}
			where, e := questSnapshotWhere(t, edit.Original, &args)
			if e != nil {
				return e
			}
			query = "UPDATE " + quote(t.Name) + " SET " + strings.Join(assignments, ",") + " WHERE " + where
			savedColumns = make([]string, len(t.Columns))
			savedCells = make([]contract.Cell, len(t.Columns))
			for i, col := range t.Columns {
				savedColumns[i] = col.Name
				if value, ok := edit.Values[col.Name]; ok {
					savedCells[i] = questDataCell(value)
				} else if edit.Original != nil && i < len(edit.Original.Original) {
					savedCells[i] = edit.Original.Original[i].Clone()
				} else {
					return connections.ErrInvalid
				}
			}
		case "delete":
			return contract.ErrUnsupported
		default:
			return contract.ErrUnsupported
		}
		tag, e := c.Exec(child, query, args...)
		if e != nil {
			var server *pgconn.PgError
			if !errors.As(e, &server) || c.IsClosed() {
				result.CommitUncertain = true
				return errors.Join(contract.ErrDataCommitUncertain, contract.ErrSQLSessionLost, e)
			}
			return e
		}
		if edit.Kind != "insert" && tag.RowsAffected() != 1 {
			return contract.ErrDataConflict
		}
		result.Applied = 1
		saved := questSavedSnapshot(t.Object, database, table, savedColumns, savedCells)
		result.Outcomes = append(result.Outcomes, contract.DataEditOutcome{Kind: edit.Kind, Original: edit.Original, Saved: saved, PreviewColumns: append([]string(nil), savedColumns...), Previews: questPreviews(savedCells)})
		return nil
	})
	if err != nil {
		result.CommitConfirmed = false
		return result, err
	}
	return result, nil
}
