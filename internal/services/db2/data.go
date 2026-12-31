package db2

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataReads() contract.DataReads {
	return contract.DataReads{AdvancedLoader: s.dataPage, Count: s.count, TableMetadata: s.dataMetadata, TableInfo: s.tableInfo}
}

func (s *Session) DataFilterModes() []string {
	return []string{"equal", "not_equal", "less", "greater", "is_null", "is_not_null"}
}

func ident(v string) string                 { return `"` + strings.ReplaceAll(v, `"`, `""`) + `"` }
func literal(v string) string               { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }
func qualified(o contract.ObjectRef) string { return ident(o.Schema) + "." + ident(o.Name) }

// Grid SQL is generated internally. Execute one statement on the captured
// agent with no schema changes and no access to a SQL document's lease.
func (s *Session) dataQuery(ctx context.Context, text string, limit int) (contract.ResultSet, error) {
	var empty contract.ResultSet
	if !s.Alive() {
		return empty, contract.ErrRevoked
	}
	r, err := s.metadata.Call(ctx, "execute_query", map[string]any{"sql": text, "maxRows": limit + 1, "timeoutSecs": s.timeout})
	if err != nil {
		return empty, err
	}
	if len(r.Result) > 8<<20 {
		return empty, contract.ErrDataPage
	}
	q, err := agentbridge.DecodeQuery(r, nil)
	if err != nil {
		return empty, err
	}
	if q.SQL.Truncated || len(q.SQL.Sets) != 1 || len(q.SQL.Sets[0].Rows) > limit {
		return empty, agentbridge.ErrProtocol
	}
	return q.SQL.Sets[0], nil
}

func (s *Session) dataObject(ctx context.Context, id int64, schema, name string, original contract.ObjectRef) (contract.ObjectRef, error) {
	o := s.Namespace(schema).Object("table", name)
	if id != s.id || !sqltext.ValidName(schema) || !sqltext.ValidName(name) || original != (contract.ObjectRef{}) && (original.Namespace() != o.Namespace() || original.Name != name) {
		return o, connections.ErrInvalid
	}
	set, err := s.dataQuery(ctx, "SELECT TYPE FROM SYSCAT.TABLES WHERE TABSCHEMA="+literal(schema)+" AND TABNAME="+literal(name), 1)
	if err != nil {
		return o, err
	}
	if len(set.Rows) != 1 || len(set.Columns) != 1 {
		return o, connections.ErrNotFound
	}
	switch set.Rows[0][0].Text {
	case "T":
	case "V":
		o.Kind = "view"
	default:
		return o, contract.ErrUnsupported
	}
	if original != (contract.ObjectRef{}) && original != o {
		return o, connections.ErrInvalid
	}
	return o, nil
}

func (s *Session) dataMetadata(ctx context.Context, id int64, schema, name string) (*contract.TableStructure, error) {
	o, err := s.dataObject(ctx, id, schema, name, contract.ObjectRef{})
	if err != nil {
		return nil, err
	}
	return s.TableMetadata(ctx, o)
}

func (s *Session) tableInfo(ctx context.Context, id int64, schema, name string) (*contract.TableInfo, error) {
	t, err := s.dataMetadata(ctx, id, schema, name)
	if err != nil {
		return nil, err
	}
	return &contract.TableInfo{Database: schema, Name: name, Kind: t.Kind, Engine: t.Engine}, nil
}

func (s *Session) count(ctx context.Context, id int64, schema, name string) (int64, error) {
	o, err := s.dataObject(ctx, id, schema, name, contract.ObjectRef{})
	if err != nil {
		return 0, err
	}
	set, err := s.dataQuery(ctx, "SELECT BIGINT(COUNT_BIG(*)) FROM "+qualified(o), 1)
	if err != nil {
		return 0, err
	}
	if len(set.Columns) != 1 || len(set.Rows) != 1 || set.Rows[0][0].Kind != contract.Integer {
		return 0, agentbridge.ErrProtocol
	}
	return strconv.ParseInt(set.Rows[0][0].Text, 10, 64)
}

func gridKind(t string) contract.CellKind {
	base, _, _ := strings.Cut(t, "(")
	switch base {
	case "INTEGER", "SMALLINT", "BIGINT":
		return contract.Integer
	case "DECIMAL", "NUMERIC", "DECFLOAT":
		return contract.Decimal
	case "CHARACTER", "VARCHAR", "CHAR":
		return contract.Text
	case "DATE", "TIME", "TIMESTAMP":
		return contract.DateTime
	case "REAL", "DOUBLE":
		return contract.Floating
	case "BOOLEAN":
		return contract.Boolean
	}
	return ""
}

func dataWhere(cols map[string]contract.CellKind, opt contract.DataOptions, mask bool) (string, error) {
	expr, err := contract.EffectiveDataExpression(opt)
	if err != nil {
		return "", err
	}
	return contract.CompileFilter(expr, func(f contract.DataFilterRule) (string, error) {
		kind, ok := cols[f.Column]
		if !ok || len(f.Value) > 4096 || !utf8.ValidString(f.Value) || strings.ContainsRune(f.Value, 0) {
			return "", connections.ErrInvalid
		}
		col := ident(f.Column)
		if f.Mode == "is_null" {
			return col + " IS NULL", nil
		}
		if f.Mode == "is_not_null" {
			return col + " IS NOT NULL", nil
		}
		op := map[string]string{"equal": "=", "not_equal": "<>", "less": "<", "greater": ">"}[f.Mode]
		if op == "" {
			return "", contract.ErrUnsupported
		}
		v := literal(f.Value)
		switch kind {
		case contract.Text:
		case contract.Integer:
			n, err := strconv.ParseInt(f.Value, 10, 64)
			if err != nil {
				return "", connections.ErrInvalid
			}
			v = strconv.FormatInt(n, 10)
		default:
			return "", contract.ErrUnsupported
		}
		if mask {
			v = "?"
		}
		return col + " " + op + " " + v, nil
	})
}

func (s *Session) dataPage(ctx context.Context, id int64, schema, name string, opt contract.DataOptions) (*contract.DataPage, error) {
	start := time.Now()
	if opt.Offset < 0 || opt.Offset > 1<<50 || opt.Limit < 1 || opt.Limit > contract.DataMaxPageSize {
		return nil, contract.ErrDataPage
	}
	if opt.After != nil || opt.UseKeyset {
		return nil, contract.ErrUnsupported
	}
	o, err := s.dataObject(ctx, id, schema, name, opt.Object)
	if err != nil {
		return nil, err
	}
	t, err := s.TableMetadata(ctx, o)
	if err != nil {
		return nil, err
	}
	if len(t.Columns) > 512 {
		return nil, contract.ErrDataPage
	}
	editable := false
	page := &contract.DataPage{Object: o, Database: schema, Table: name, Offset: opt.Offset, Limit: opt.Limit, Editable: &editable, LiveRead: true, PagingMode: "offset", ColumnMetadata: t.Columns, FilterColumns: []string{}}
	cols := make(map[string]contract.CellKind)
	var projection, keys []string
	for i, col := range t.Columns {
		kind := gridKind(col.DataType)
		if kind == "" {
			return nil, contract.ErrUnsupported
		}
		cols[col.Name] = kind
		page.ColumnMetadata[i].ValueKind = kind
		page.Columns = append(page.Columns, col.Name)
		page.ColumnKinds = append(page.ColumnKinds, col.DataType)
		expr := ident(col.Name)
		if kind == contract.Text {
			expr = "SUBSTRING(" + expr + ",1,1025,CODEUNITS32) AS " + expr
		}
		projection = append(projection, expr)
		if kind == contract.Integer || kind == contract.Text {
			page.FilterColumns = append(page.FilterColumns, col.Name)
		}
		if col.Key == "PRI" && !col.Nullable {
			keys = append(keys, col.Name)
		}
	}
	scope, err := s.editScope(ctx, t)
	if err != nil {
		return nil, err
	}
	editable = scope != ""
	if editable {
		page.ColumnEditKinds = make(map[string][]string, len(t.Columns))
		for _, c := range t.Columns {
			if c.Key == "PRI" {
				page.ColumnEditKinds[c.Name] = []string{"insert"}
			} else {
				page.ColumnEditKinds[c.Name] = []string{"insert", "update"}
			}
		}
	}
	sorts := opt.Sorts
	if opt.SortColumn != "" {
		if len(sorts) > 0 {
			return nil, connections.ErrInvalid
		}
		sorts = []contract.DataSortRule{{Column: opt.SortColumn, Descending: opt.SortDescending}}
	}
	if len(sorts) > 16 {
		return nil, connections.ErrInvalid
	}
	seen := map[string]bool{}
	var order []string
	for _, r := range sorts {
		if _, ok := cols[r.Column]; !ok || seen[r.Column] {
			return nil, connections.ErrInvalid
		}
		seen[r.Column] = true
		// Order by the full source value, even when the projection is bounded.
		term := "src." + ident(r.Column)
		if r.Descending {
			term += " DESC"
		}
		order = append(order, term)
	}
	for _, key := range keys {
		if !seen[key] {
			order = append(order, "src."+ident(key))
		}
	}
	page.StableOrder = len(keys) > 0
	stmt := func(mask bool) (string, error) {
		where, err := dataWhere(cols, opt, mask)
		if err != nil {
			return "", err
		}
		text := "SELECT " + strings.Join(projection, ",") + " FROM " + qualified(o) + " AS src"
		if where != "" {
			text += " WHERE " + where
		}
		if len(order) > 0 {
			text += " ORDER BY " + strings.Join(order, ",")
		}
		return text + fmt.Sprintf(" OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", opt.Offset, opt.Limit+1), nil
	}
	sql, err := stmt(false)
	if err != nil {
		return nil, err
	}
	page.QuerySQL, err = stmt(true)
	if err != nil {
		return nil, err
	}
	set, err := s.dataQuery(ctx, sql, opt.Limit+1)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != len(t.Columns) {
		return nil, agentbridge.ErrProtocol
	}
	for i, c := range set.Columns {
		if c.Name != t.Columns[i].Name {
			return nil, agentbridge.ErrProtocol
		}
	}
	page.HasMore = len(set.Rows) > opt.Limit
	for _, row := range set.Rows[:min(len(set.Rows), opt.Limit)] {
		values := make([]contract.DataCell, len(row))
		for i, v := range row {
			if v.Kind != contract.Null && v.Kind != page.ColumnMetadata[i].ValueKind {
				return nil, agentbridge.ErrProtocol
			}
			if v.Kind == contract.Text && utf8.RuneCountInString(v.Text) > 1024 {
				v.Text = string([]rune(v.Text)[:1024])
				v.Truncated = true
			}
			values[i] = contract.DataCell{Value: &v, Null: v.Kind == contract.Null, Text: v.Display(), Truncated: v.Truncated}
		}
		page.Rows = append(page.Rows, values)
		snap := agentbridge.OriginalGridRow(t, scope, row)
		var ref *contract.RowRef
		if snap != nil {
			ref = &snap.Ref
		}
		page.RowRefs = append(page.RowRefs, ref)
		page.RowSnapshots = append(page.RowSnapshots, snap)
	}
	page.CompletedAt = time.Now()
	page.Duration = page.CompletedAt.Sub(start)
	return page, nil
}
