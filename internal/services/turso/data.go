package turso

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	if !s.Alive() {
		return nil, contract.ErrRevoked
	}
	return []contract.Namespace{{Ref: s.Namespace("main"), Label: "main"}}, nil
}

func checkNamespace(s *Session, n contract.NamespaceRef) error {
	if !s.Alive() {
		return contract.ErrRevoked
	}
	if n.ProfileID != s.ProfileID() || n.Catalog != "main" || n.Schema != "" {
		return connections.ErrInvalid
	}
	return nil
}

func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if err := checkNamespace(s, n); err != nil {
		return nil, err
	}
	set, err := s.sql(ctx, "SELECT name,type FROM sqlite_schema WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return nil, err
	}
	rows := resultRows(set)
	out := make([]contract.DBObject, 0, len(rows))
	for _, row := range rows {
		if len(row) < 2 {
			continue
		}
		name := row[0].Text
		kind := strings.ToUpper(row[1].Text)
		if kind == "VIEW" {
			kind = "VIEW"
		} else {
			kind = "TABLE"
		}
		if name == "" {
			continue
		}
		out = append(out, contract.DBObject{Ref: n.Object(strings.ToLower(kind), name), Name: name, Kind: kind, Engine: "Turso libSQL"})
	}
	return out, nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if o.ProfileID != s.ProfileID() || o.Catalog != "main" || o.Schema != "" || o.Name == "" {
		return nil, connections.ErrInvalid
	}
	kind := strings.ToUpper(o.Kind)
	if kind != "TABLE" && kind != "table" && kind != "VIEW" && kind != "view" {
		return nil, contract.ErrUnsupported
	}
	set, err := s.sql(ctx, "PRAGMA table_info("+quoteIdentifier(o.Name)+")")
	if err != nil {
		return nil, err
	}
	t := &contract.TableStructure{Object: o, Database: "main", Name: o.Name, Kind: kind, Engine: "Turso libSQL", Editable: kind == "TABLE" && !s.profile.TursoOptions.ReadOnly}
	for i, row := range resultRows(set) {
		if len(row) < 6 {
			continue
		}
		name := row[1].Text
		typ := row[2].Text
		nullable := row[3].Text == "0"
		pk := row[5].Text != "0"
		t.Columns = append(t.Columns, contract.StructureColumn{Name: name, Type: typ, DataType: typ, Position: int64(i + 1), Nullable: nullable, Key: func() string {
			if pk {
				return "PRI"
			}
			return ""
		}(), ValueKind: contract.Text})
	}
	return t, nil
}

func (s *Session) ReserveDataDocument(o contract.ObjectRef) (contract.DataDocumentLease, error) {
	if o.ProfileID != s.ProfileID() || o.Catalog != "main" || o.Name == "" {
		return nil, connections.ErrInvalid
	}
	return &dataLease{session: s, object: o}, nil
}

type dataLease struct {
	session *Session
	object  contract.ObjectRef
	mu      sync.Mutex
	closed  bool
}

func (l *dataLease) Close() error { l.mu.Lock(); l.closed = true; l.mu.Unlock(); return nil }
func (l *dataLease) ensure() error {
	l.mu.Lock()
	c := l.closed
	l.mu.Unlock()
	if c || !l.session.Alive() {
		return contract.ErrRevoked
	}
	return nil
}
func (l *dataLease) Runtime() contract.DataRuntime {
	r := l.session.DataRuntime()
	r.ReserveDocument = nil
	r.AdvancedLoader = func(ctx context.Context, id int64, db, t string, o contract.DataOptions) (*contract.DataPage, error) {
		if e := l.ensure(); e != nil {
			return nil, e
		}
		return l.session.page(ctx, id, db, t, o)
	}
	r.Saver = func(ctx context.Context, id int64, db, t string, e []contract.DataEdit) (*contract.DataEditResult, error) {
		if x := l.ensure(); x != nil {
			return nil, x
		}
		return l.session.save(ctx, l.object, e)
	}
	return r
}

func (s *Session) DataRuntime() contract.DataRuntime {
	return contract.DataRuntime{PageCancellationAcknowledged: true, Capabilities: s.Capabilities(), AdvancedLoader: s.page, Saver: func(ctx context.Context, id int64, db, t string, e []contract.DataEdit) (*contract.DataEditResult, error) {
		return s.save(ctx, contract.ObjectRef{ProfileID: id, Catalog: db, Kind: "table", Name: t}, e)
	}, TableMetadata: func(ctx context.Context, id int64, db, t string) (*contract.TableStructure, error) {
		return s.TableMetadata(ctx, contract.ObjectRef{ProfileID: id, Catalog: db, Kind: "table", Name: t})
	}, Count: func(ctx context.Context, id int64, db, t string) (int64, error) { return s.count(ctx, id, db, t) }, JSONL: s.jsonl, ExportFormats: []string{"jsonl", "json"}, EditKinds: []string{"insert", "update", "delete"}, ReadScopeHint: "Turso libSQL live SELECT read"}
}

func (s *Session) page(ctx context.Context, id int64, db, t string, o contract.DataOptions) (*contract.DataPage, error) {
	if id != s.ProfileID() || db != "main" || t == "" || o.Offset < 0 || o.Limit < 1 || o.Limit > 1000 {
		return nil, connections.ErrInvalid
	}
	meta, err := s.TableMetadata(ctx, contract.ObjectRef{ProfileID: id, Catalog: db, Kind: "table", Name: t})
	if err != nil {
		return nil, err
	}
	cols := make([]string, len(meta.Columns))
	for i, c := range meta.Columns {
		cols[i] = c.Name
	}
	selectCols := make([]string, len(cols))
	for i, c := range cols {
		selectCols[i] = quoteIdentifier(c)
	}
	set, err := s.sql(ctx, "SELECT "+strings.Join(selectCols, ",")+" FROM "+quoteIdentifier(t)+" LIMIT "+strconv.Itoa(o.Limit+1)+" OFFSET "+strconv.FormatInt(o.Offset, 10))
	if err != nil {
		return nil, err
	}
	rows := resultRows(set)
	more := len(rows) > o.Limit
	if more {
		rows = rows[:o.Limit]
	}
	editable := !s.profile.TursoOptions.ReadOnly
	obj := o.Object
	if obj.ProfileID == 0 {
		obj = contract.ObjectRef{ProfileID: id, Catalog: db, Kind: "table", Name: t}
	}
	p := &contract.DataPage{Object: obj, Editable: &editable, Database: db, Table: t, Columns: cols, Offset: o.Offset, Limit: o.Limit, HasMore: more, LiveRead: true, PagingMode: "offset", ColumnMetadata: meta.Columns, ColumnKinds: make([]string, len(cols))}
	for i, c := range meta.Columns {
		p.ColumnKinds[i] = c.DataType
	}
	for _, row := range rows {
		cells := make([]contract.DataCell, len(cols))
		orig := make([]contract.Cell, len(cols))
		values := make([][]byte, len(cols))
		for i := range cols {
			cell := contract.Cell{Kind: contract.Null}
			if i < len(row) {
				cell = row[i].Clone()
			}
			orig[i] = cell.Clone()
			if cell.Kind != contract.Null {
				values[i] = []byte(cell.Text)
			}
			v := cell.Clone()
			cells[i] = contract.DataCell{Value: &v, Text: v.Display(), Null: v.Kind == contract.Null}
		}
		ref := contract.RowRef{Object: obj, Database: db, Table: t, Columns: append([]string(nil), cols...), Values: values, TypedValues: cloneCells(orig)}
		p.Rows = append(p.Rows, cells)
		p.RowRefs = append(p.RowRefs, &ref)
		p.RowSnapshots = append(p.RowSnapshots, &contract.RowSnapshot{Ref: ref, Mode: "values", Original: orig, Columns: append([]string(nil), cols...)})
	}
	return p, nil
}

func cloneCells(in []contract.Cell) []contract.Cell {
	out := make([]contract.Cell, len(in))
	for i, c := range in {
		out[i] = c.Clone()
	}
	return out
}
func cellLiteral(c contract.Cell) string {
	if c.Kind == contract.Null {
		return "NULL"
	}
	if c.Kind == contract.Integer || c.Kind == contract.Floating {
		return c.Text
	}
	return "'" + strings.ReplaceAll(c.Text, "'", "''") + "'"
}
func dataValueCell(v contract.DataValue) contract.Cell {
	if v.Null || v.Kind == contract.Null {
		return contract.Cell{Kind: contract.Null}
	}
	return contract.Cell{Kind: v.Kind, Text: v.Text, Bytes: append([]byte(nil), v.Bytes...)}
}
func whereSnapshot(snapshot *contract.RowSnapshot) string {
	parts := make([]string, 0, len(snapshot.Columns))
	for i, c := range snapshot.Columns {
		if i >= len(snapshot.Original) {
			break
		}
		parts = append(parts, quoteIdentifier(c)+" = "+cellLiteral(snapshot.Original[i]))
	}
	return strings.Join(parts, " AND ")
}

func (s *Session) save(ctx context.Context, obj contract.ObjectRef, edits []contract.DataEdit) (*contract.DataEditResult, error) {
	if s.profile.TursoOptions.ReadOnly {
		return nil, contract.ErrUnsupported
	}
	if len(edits) != 1 {
		return nil, contract.ErrUnsupported
	}
	e := edits[0]
	r := &contract.DataEditResult{RefreshRequired: true, CommitConfirmed: true}
	if e.Kind != "insert" && e.Original == nil {
		return nil, connections.ErrInvalid
	}
	var q string
	switch e.Kind {
	case "insert":
		if len(e.Values) == 0 {
			return nil, connections.ErrInvalid
		}
		type pair struct{ name, value string }
		pairs := make([]pair, 0, len(e.Values))
		for n, v := range e.Values {
			pairs = append(pairs, pair{name: n, value: cellLiteral(dataValueCell(v))})
		}
		sort.Slice(pairs, func(i, j int) bool { return pairs[i].name < pairs[j].name })
		names := make([]string, len(pairs))
		vals := make([]string, len(pairs))
		for i, p := range pairs {
			names[i], vals[i] = quoteIdentifier(p.name), p.value
		}
		q = "INSERT INTO " + quoteIdentifier(obj.Name) + " (" + strings.Join(names, ",") + ") VALUES (" + strings.Join(vals, ",") + ")"
	case "update":
		if len(e.Values) == 0 {
			return nil, connections.ErrInvalid
		}
		sets := make([]string, 0, len(e.Values))
		for n, v := range e.Values {
			sets = append(sets, quoteIdentifier(n)+" = "+cellLiteral(dataValueCell(v)))
		}
		sort.Strings(sets)
		q = "UPDATE " + quoteIdentifier(obj.Name) + " SET " + strings.Join(sets, ",") + " WHERE " + whereSnapshot(e.Original)
	case "delete":
		q = "DELETE FROM " + quoteIdentifier(obj.Name) + " WHERE " + whereSnapshot(e.Original)
	default:
		return nil, contract.ErrUnsupported
	}
	set, err := s.sql(ctx, q)
	if err != nil {
		r.CommitConfirmed = false
		return r, err
	}
	r.Applied = int(set.AffectedRowCount)
	if e.Kind == "insert" && r.Applied == 0 {
		r.Applied = 1
	}
	if e.Kind != "insert" && r.Applied != 1 {
		return r, contract.ErrDataConflict
	}
	saved := savedSnapshot(obj, e)
	r.Outcomes = []contract.DataEditOutcome{{Kind: e.Kind, Original: e.Original, Saved: saved, PreviewColumns: append([]string(nil), saved.Columns...), Previews: snapshotPreviews(saved)}}
	return r, nil
}

func savedSnapshot(obj contract.ObjectRef, edit contract.DataEdit) *contract.RowSnapshot {
	if edit.Kind == "insert" {
		keys := make([]string, 0, len(edit.Values))
		for key := range edit.Values {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		cells := make([]contract.Cell, len(keys))
		for i, key := range keys {
			cells[i] = dataValueCell(edit.Values[key])
		}
		return makeSnapshot(obj, keys, cells)
	}
	if edit.Original == nil {
		return nil
	}
	cells := cloneCells(edit.Original.Original)
	for key, value := range edit.Values {
		for i, column := range edit.Original.Columns {
			if column == key && i < len(cells) {
				cells[i] = dataValueCell(value)
			}
		}
	}
	return makeSnapshot(obj, edit.Original.Columns, cells)
}

func makeSnapshot(obj contract.ObjectRef, columns []string, cells []contract.Cell) *contract.RowSnapshot {
	values := make([][]byte, len(cells))
	for i, cell := range cells {
		if cell.Kind != contract.Null {
			values[i] = []byte(cell.Text)
		}
	}
	ref := contract.RowRef{Object: obj, Database: obj.Catalog, Table: obj.Name, Columns: append([]string(nil), columns...), Values: values, TypedValues: cloneCells(cells)}
	return &contract.RowSnapshot{Ref: ref, Mode: "values", Original: cloneCells(cells), Columns: append([]string(nil), columns...)}
}

func snapshotPreviews(snapshot *contract.RowSnapshot) []contract.DataCell {
	if snapshot == nil {
		return nil
	}
	out := make([]contract.DataCell, len(snapshot.Original))
	for i, cell := range snapshot.Original {
		c := cell.Clone()
		out[i] = contract.DataCell{Value: &c, Text: c.Display(), Null: c.Kind == contract.Null}
	}
	return out
}
func (s *Session) count(ctx context.Context, id int64, db, t string) (int64, error) {
	if id != s.ProfileID() || db != "main" {
		return 0, connections.ErrInvalid
	}
	set, err := s.sql(ctx, "SELECT count(*) FROM "+quoteIdentifier(t))
	if err != nil {
		return 0, err
	}
	rows := resultRows(set)
	if len(rows) != 1 || len(rows[0]) != 1 {
		return 0, errors.New("invalid Turso count result")
	}
	n, err := strconv.ParseInt(rows[0][0].Text, 10, 64)
	return n, err
}
func (s *Session) jsonl(ctx context.Context, o contract.ObjectRef, w io.Writer) error {
	p, err := s.page(ctx, o.ProfileID, o.Catalog, o.Name, contract.DataOptions{Object: o, Limit: 1000})
	if err != nil {
		return err
	}
	for _, row := range p.Rows {
		m := map[string]any{}
		for i, c := range p.Columns {
			if i >= len(row) {
				continue
			}
			if row[i].Value == nil || row[i].Value.Kind == contract.Null {
				m[c] = nil
			} else {
				m[c] = row[i].Value.Text
			}
		}
		raw, _ := json.Marshal(m)
		if _, err = w.Write(append(raw, '\n')); err != nil {
			return err
		}
	}
	return nil
}

var _ contract.MetadataProvider = (*Session)(nil)
var _ contract.DataProvider = (*Session)(nil)
var _ contract.DataDocumentsProvider = (*Session)(nil)
