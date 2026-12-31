package agentbridge

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (dialect GridDialect) dataWhere(cols map[string]contract.CellKind, opt contract.DataOptions, mask bool) (string, error) {
	expr, err := contract.EffectiveDataExpression(opt)
	if err != nil {
		return "", err
	}
	return contract.CompileFilter(expr, func(f contract.DataFilterRule) (string, error) {
		kind, ok := cols[f.Column]
		if !ok || len(f.Value) > 4096 || !utf8.ValidString(f.Value) || strings.ContainsRune(f.Value, 0) {
			return "", ErrRequest
		}
		col := dialect.Ident(f.Column)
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
		v := "'" + strings.ReplaceAll(f.Value, "'", "''") + "'"
		switch kind {
		case contract.Text:
			if dialect.TextLiteral != nil {
				v = dialect.TextLiteral(f.Value)
			}
		case contract.Integer:
			n, err := strconv.ParseInt(f.Value, 10, 64)
			if err != nil {
				return "", ErrRequest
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

// GridDialect supplies SQL syntax and the original session for bounded scalar
// pages. The adapter verifies the object and all identifiers before calling.
type GridDialect struct {
	AllowUnqualified bool
	CatalogOnly      bool
	UnenforcedKeys   bool
	Ident            func(string) string
	Target           func(contract.ObjectRef) string
	TextLiteral      func(string) string
	Kind             func(string) contract.CellKind
	Preview          func(string) string
	Paginate         func(string, int64, int) string
	Query            func(context.Context, string, int) (contract.ResultSet, error)
	EditScope        func(context.Context, *contract.TableStructure) (string, error)
}

// LoadGrid reads one live page plus a lookahead row. Filters and sorting use
// the original fields even when the projection bounds the displayed text.
func (dialect GridDialect) LoadGrid(ctx context.Context, t *contract.TableStructure, opt contract.DataOptions, start time.Time) (*contract.DataPage, error) {
	if t == nil || len(t.Columns) == 0 || opt.Limit < 1 || opt.Limit > contract.DataMaxPageSize || opt.Offset < 0 || dialect.Ident == nil || dialect.Kind == nil || dialect.Query == nil || dialect.Preview == nil || dialect.Paginate == nil {
		return nil, ErrRequest
	}
	o := t.Object
	schema, name := o.Schema, o.Name
	if dialect.CatalogOnly {
		schema = o.Catalog
	}
	ident := dialect.Ident
	editable := false
	page := &contract.DataPage{Object: o, Database: schema, Table: name, Offset: opt.Offset, Limit: opt.Limit, Editable: &editable, LiveRead: true, PagingMode: "offset", ColumnMetadata: t.Columns, FilterColumns: []string{}}
	cols := make(map[string]contract.CellKind)
	var projection, keys []string
	for i, col := range t.Columns {
		kind := dialect.Kind(col.DataType)
		if kind == "" {
			return nil, contract.ErrUnsupported
		}
		cols[col.Name] = kind
		page.ColumnMetadata[i].ValueKind = kind
		page.Columns = append(page.Columns, col.Name)
		page.ColumnKinds = append(page.ColumnKinds, col.DataType)
		expr := ident(col.Name)
		if kind == contract.Text {
			expr = dialect.Preview(expr)
		}
		projection = append(projection, expr)
		if kind == contract.Integer || kind == contract.Text {
			page.FilterColumns = append(page.FilterColumns, col.Name)
		}
		if col.Key == "PRI" && !col.Nullable {
			keys = append(keys, col.Name)
		}
	}
	var scope string
	if dialect.EditScope != nil {
		var err error
		scope, err = dialect.EditScope(ctx, t)
		if err != nil {
			return nil, err
		}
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
			return nil, ErrRequest
		}
		sorts = []contract.DataSortRule{{Column: opt.SortColumn, Descending: opt.SortDescending}}
	}
	if len(sorts) > 16 {
		return nil, ErrRequest
	}
	seen := map[string]bool{}
	var order []string
	for _, r := range sorts {
		if _, ok := cols[r.Column]; !ok || seen[r.Column] {
			return nil, ErrRequest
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
	page.StableOrder = len(keys) > 0 && !dialect.UnenforcedKeys
	stmt := func(mask bool) (string, error) {
		where, err := dialect.dataWhere(cols, opt, mask)
		if err != nil {
			return "", err
		}
		target := ident(o.Name)
		if dialect.Target != nil {
			target = dialect.Target(o)
		} else if schema != "" || !dialect.AllowUnqualified {
			target = ident(schema) + "." + target
		}
		text := strings.Join(projection, ",") + " FROM " + target + " AS src"
		if where != "" {
			text += " WHERE " + where
		}
		if len(order) > 0 {
			text += " ORDER BY " + strings.Join(order, ",")
		}
		return dialect.Paginate(text, opt.Offset, opt.Limit+1), nil
	}
	sql, err := stmt(false)
	if err != nil {
		return nil, err
	}
	page.QuerySQL, err = stmt(true)
	if err != nil {
		return nil, err
	}
	set, err := dialect.Query(ctx, sql, opt.Limit+1)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != len(t.Columns) || len(set.Rows) > opt.Limit+1 {
		return nil, ErrProtocol
	}
	for i, c := range set.Columns {
		if c.Name != t.Columns[i].Name {
			return nil, ErrProtocol
		}
	}
	page.HasMore = len(set.Rows) > opt.Limit
	for _, row := range set.Rows[:min(len(set.Rows), opt.Limit)] {
		if len(row) != len(t.Columns) {
			return nil, ErrProtocol
		}
		values := make([]contract.DataCell, len(row))
		for i, v := range row {
			if v.Kind != contract.Null && v.Kind != page.ColumnMetadata[i].ValueKind {
				return nil, ErrProtocol
			}
			if v.Kind == contract.Text && utf8.RuneCountInString(v.Text) > 1024 {
				v.Text = string([]rune(v.Text)[:1024])
				v.Truncated = true
			}
			values[i] = contract.DataCell{Value: &v, Null: v.Kind == contract.Null, Text: v.Display(), Truncated: v.Truncated}
		}
		page.Rows = append(page.Rows, values)
		snap := OriginalGridRow(t, scope, row)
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
