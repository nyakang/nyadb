package access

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
	return contract.DataReads{AdvancedLoader: s.page, Count: s.count, TableMetadata: s.structure, TableInfo: s.info}
}

func (s *Session) DataFilterModes() []string {
	return []string{"equal", "not_equal", "less", "greater", "is_null", "is_not_null"}
}

func validIdentifier(name string) bool {
	return sqltext.ValidName(name) && !strings.ContainsAny(name, "[];")
}

func bracket(name string) string { return "[" + name + "]" }

func (s *Session) target(ctx context.Context, id int64, catalog, name string, requested contract.ObjectRef) (contract.ObjectRef, error) {
	n := s.Namespace("")
	if id != s.id || catalog != s.Catalog() || !validIdentifier(name) || requested != (contract.ObjectRef{}) && (requested.Namespace() != n || requested.Name != name) {
		return contract.ObjectRef{}, connections.ErrInvalid
	}
	items, err := s.Browse(ctx, n)
	if err != nil {
		return contract.ObjectRef{}, err
	}
	for _, item := range items {
		if item.Name != name {
			continue
		}
		if requested != (contract.ObjectRef{}) && requested != item.Ref {
			return contract.ObjectRef{}, connections.ErrInvalid
		}
		return item.Ref, nil
	}
	return contract.ObjectRef{}, connections.ErrNotFound
}

// target already verified the exact file, object and kind in the native catalog.
func (s *Session) gridStructure(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	label := "表"
	if o.Kind == "view" {
		label = "视图"
	}
	return s.describe(ctx, &contract.TableStructure{Object: o, Database: o.Catalog, Name: o.Name, Engine: "Access", Kind: label})
}

func (s *Session) structure(ctx context.Context, id int64, catalog, name string) (*contract.TableStructure, error) {
	o, err := s.target(ctx, id, catalog, name, contract.ObjectRef{})
	if err != nil {
		return nil, err
	}
	return s.gridStructure(ctx, o)
}

func (s *Session) info(ctx context.Context, id int64, catalog, name string) (*contract.TableInfo, error) {
	t, err := s.structure(ctx, id, catalog, name)
	if err != nil {
		return nil, err
	}
	return &contract.TableInfo{Database: catalog, Name: name, Kind: t.Kind, Engine: t.Engine}, nil
}

func (s *Session) selectRows(ctx context.Context, query string, limit int) (contract.ResultSet, error) {
	var empty contract.ResultSet
	if !s.Alive() || !s.sameFile() {
		return empty, contract.ErrRevoked
	}
	r, err := s.metadata.Call(ctx, "execute_query", map[string]any{"sql": query, "maxRows": limit + 1, "timeoutSecs": s.timeout})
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

func (s *Session) count(ctx context.Context, id int64, catalog, name string) (int64, error) {
	o, err := s.target(ctx, id, catalog, name, contract.ObjectRef{})
	if err != nil {
		return 0, err
	}
	set, err := s.selectRows(ctx, "SELECT COUNT(*) FROM "+bracket(o.Name), 1)
	if err != nil {
		return 0, err
	}
	if len(set.Columns) != 1 || len(set.Rows) != 1 || set.Rows[0][0].Kind != contract.Integer {
		return 0, agentbridge.ErrProtocol
	}
	return strconv.ParseInt(set.Rows[0][0].Text, 10, 64)
}

func columnKind(c contract.StructureColumn) contract.CellKind {
	switch c.DataType {
	case "SMALLINT", "INTEGER", "BIGINT", "TINYINT":
		return contract.Integer
	case "CHAR", "VARCHAR":
		if c.CharacterMaxLength != nil && *c.CharacterMaxLength > 0 && *c.CharacterMaxLength <= 1024 {
			return contract.Text
		}
	case "DECIMAL", "NUMERIC":
		return contract.Decimal
	case "REAL", "DOUBLE", "FLOAT":
		return contract.Floating
	case "TIMESTAMP", "DATE", "TIME":
		return contract.DateTime
	case "BOOLEAN":
		return contract.Boolean
	}
	return ""
}

func pageConditions(cols map[string]contract.CellKind, opt contract.DataOptions, mask bool) (string, error) {
	expr, err := contract.EffectiveDataExpression(opt)
	if err != nil {
		return "", err
	}
	return contract.CompileFilter(expr, func(f contract.DataFilterRule) (string, error) {
		kind, ok := cols[f.Column]
		if !ok {
			return "", connections.ErrInvalid
		}
		column := bracket(f.Column)
		switch f.Mode {
		case "is_null":
			return column + " IS NULL", nil
		case "is_not_null":
			return column + " IS NOT NULL", nil
		}
		op := map[string]string{"equal": "=", "not_equal": "<>", "less": "<", "greater": ">"}[f.Mode]
		if op == "" {
			return "", contract.ErrUnsupported
		}
		var val string
		switch kind {
		case contract.Integer:
			n, err := strconv.ParseInt(f.Value, 10, 64)
			if err != nil {
				return "", connections.ErrInvalid
			}
			val = strconv.FormatInt(n, 10)
		case contract.Text:
			if !utf8.ValidString(f.Value) || len(f.Value) > 4096 || strings.ContainsRune(f.Value, 0) {
				return "", connections.ErrInvalid
			}
			val = "'" + strings.ReplaceAll(f.Value, "'", "''") + "'"
		default:
			return "", contract.ErrUnsupported
		}
		if mask {
			val = "?"
		}
		return column + op + val, nil
	})
}

func (s *Session) page(ctx context.Context, id int64, catalog, name string, opt contract.DataOptions) (*contract.DataPage, error) {
	start := time.Now()
	if opt.Offset < 0 || opt.Offset > 1<<31-1 || opt.Limit < 1 || opt.Limit > contract.DataMaxPageSize {
		return nil, contract.ErrDataPage
	}
	if opt.UseKeyset || opt.After != nil {
		return nil, contract.ErrUnsupported
	}
	o, err := s.target(ctx, id, catalog, name, opt.Object)
	if err != nil {
		return nil, err
	}
	t, err := s.gridStructure(ctx, o)
	if err != nil {
		return nil, err
	}
	editable := false
	p := &contract.DataPage{Object: o, Database: catalog, Table: name, Limit: opt.Limit, Offset: opt.Offset, PagingMode: "offset", LiveRead: true, ColumnMetadata: t.Columns, Editable: &editable, FilterColumns: []string{}}
	cols := map[string]contract.CellKind{}
	var names, keys, terms []string
	for i, c := range t.Columns {
		kind := columnKind(c)
		if kind == "" || !validIdentifier(c.Name) {
			return nil, contract.ErrUnsupported
		}
		p.ColumnMetadata[i].ValueKind = kind
		p.Columns = append(p.Columns, c.Name)
		p.ColumnKinds = append(p.ColumnKinds, c.DataType)
		cols[c.Name] = kind
		names = append(names, bracket(c.Name))
		if kind == contract.Text || kind == contract.Integer {
			p.FilterColumns = append(p.FilterColumns, c.Name)
		}
		if c.Key == "PRI" && !c.Nullable {
			keys = append(keys, c.Name)
		}
	}
	scope, err := s.editScope(ctx, t)
	if err != nil {
		return nil, err
	}
	editable = scope != ""
	if editable {
		p.ColumnEditKinds = map[string][]string{}
		for _, c := range t.Columns {
			p.ColumnEditKinds[c.Name] = []string{"insert"}
			if c.Key != "PRI" {
				p.ColumnEditKinds[c.Name] = append(p.ColumnEditKinds[c.Name], "update")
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
	for _, sort := range sorts {
		if cols[sort.Column] == "" || seen[sort.Column] {
			return nil, connections.ErrInvalid
		}
		seen[sort.Column] = true
		term := bracket(sort.Column)
		if sort.Descending {
			term += " DESC"
		}
		terms = append(terms, term)
	}
	for _, key := range keys {
		if !seen[key] {
			terms = append(terms, bracket(key))
		}
	}
	p.StableOrder = len(keys) > 0
	query := func(mask bool) (string, error) {
		where, err := pageConditions(cols, opt, mask)
		if err != nil {
			return "", err
		}
		sql := "SELECT " + strings.Join(names, ",") + " FROM " + bracket(o.Name)
		if where != "" {
			sql += " WHERE " + where
		}
		if len(terms) > 0 {
			sql += " ORDER BY " + strings.Join(terms, ",")
		}
		return sql + fmt.Sprintf(" OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", opt.Offset, opt.Limit+1), nil
	}
	text, err := query(false)
	if err != nil {
		return nil, err
	}
	p.QuerySQL, err = query(true)
	if err != nil {
		return nil, err
	}
	set, err := s.selectRows(ctx, text, opt.Limit+1)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != len(t.Columns) {
		return nil, agentbridge.ErrProtocol
	}
	for i, c := range set.Columns {
		if c.Name != p.Columns[i] {
			return nil, agentbridge.ErrProtocol
		}
	}
	p.HasMore = len(set.Rows) > opt.Limit
	for _, row := range set.Rows[:min(len(set.Rows), opt.Limit)] {
		cells := make([]contract.DataCell, len(row))
		for i, v := range row {
			if v.Kind != contract.Null && v.Kind != t.Columns[i].ValueKind || v.Truncated || utf8.RuneCountInString(v.Text) > 1024 {
				return nil, agentbridge.ErrProtocol
			}
			cells[i] = contract.DataCell{Value: &v, Text: v.Display(), Null: v.Kind == contract.Null}
		}
		p.Rows = append(p.Rows, cells)
		snap := agentbridge.OriginalGridRow(t, scope, row)
		var ref *contract.RowRef
		if snap != nil {
			ref = &snap.Ref
		}
		p.RowRefs = append(p.RowRefs, ref)
		p.RowSnapshots = append(p.RowSnapshots, snap)
	}
	p.CompletedAt = time.Now()
	p.Duration = p.CompletedAt.Sub(start)
	return p, nil
}
