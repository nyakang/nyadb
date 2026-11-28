package manticore

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func resultWarnings(r contract.SQLResult) string {
	var warnings []string
	for _, step := range r.Steps {
		if step.Warning != "" {
			warnings = append(warnings, step.Warning)
		}
	}
	return strings.Join(warnings, "\n")
}

func distributedColumns(columns []contract.Column) ([]contract.StructureColumn, error) {
	if len(columns) == 0 || len(columns) > 512 {
		return nil, contract.ErrDataPage
	}
	seen := map[string]bool{}
	result := make([]contract.StructureColumn, len(columns))
	for i, c := range columns {
		if !validName(c.Name) || seen[c.Name] {
			return nil, contract.ErrDataPage
		}
		seen[c.Name] = true
		typ := strings.ToLower(c.DatabaseType)
		switch typ {
		case "unsigned int", "unsigned integer":
			typ = "uint"
		case "int":
			typ = "integer"
		}
		// CHAR can be a stored full-text field or string attribute. The wire
		// alone cannot grant string-filter/sort semantics or stored-field edits.
		result[i] = contract.StructureColumn{Name: c.Name, Type: c.DatabaseType, DataType: typ, ValueKind: valueKind(c.DatabaseType), Position: int64(i + 1)}
	}
	return result, nil
}

func (d *dataLease) distributedShape(ctx context.Context, owner *queryLease, m *contract.TableStructure) (*contract.TableStructure, contract.SQLResult, error) {
	r, err := owner.Execute(ctx, d.object.Catalog, "SELECT * FROM "+quote(d.object.Catalog)+"."+quote(d.object.Name)+" LIMIT 0")
	if err != nil {
		return nil, r, err
	}
	if len(r.Sets) != 1 {
		return nil, r, contract.ErrDataPage
	}
	columns, err := distributedColumns(r.Sets[0].Columns)
	if err != nil {
		return nil, r, err
	}
	copy := *m
	copy.Columns = columns
	return &copy, r, nil
}

func (d *dataLease) distributedPage(ctx context.Context, m *contract.TableStructure, o contract.DataOptions, start time.Time) (*contract.DataPage, error) {
	d.mu.Lock()
	if d.pageSequence == ^uint64(0) {
		d.mu.Unlock()
		return nil, contract.ErrDataPage
	}
	d.pageSequence++
	sequence := d.pageSequence
	d.mu.Unlock()
	shape, probe, err := d.distributedShape(ctx, d.primary, m)
	if err != nil {
		return nil, err
	}
	q, err := selectData(shape, o, nil, o.Offset, o.Limit+1)
	if err != nil {
		return nil, err
	}
	r, err := d.primary.Execute(ctx, d.object.Catalog, q.sql)
	if err != nil {
		return nil, err
	}
	if len(r.Sets) != 1 || r.Truncated || len(r.Sets[0].Truncation) != 0 || len(r.Sets[0].Rows) > o.Limit+1 {
		return nil, contract.ErrDataPage
	}
	set := r.Sets[0]
	columns, err := distributedColumns(set.Columns)
	if err != nil {
		return nil, err
	}
	readonly := false
	p := &contract.DataPage{Object: d.object, Database: d.object.Catalog, Table: d.object.Name, Offset: o.Offset, Limit: o.Limit, Editable: &readonly, EditKinds: []string{}, ColumnEditKinds: map[string][]string{}, FilterColumns: []string{}, SortColumns: []string{}, LiveRead: true, PagingMode: "offset", QuerySQL: q.display, ColumnMetadata: columns, ReadNotice: "分布式读取：字段取决于当前匹配来源，重复 ID 可能合并；跨页读取没有一致快照。"}
	for _, c := range columns {
		p.Columns = append(p.Columns, c.Name)
		p.ColumnKinds = append(p.ColumnKinds, c.DataType)
		if _, err := nativeLiteral(c, sortProbeValue(c)); err == nil {
			p.FilterColumns = append(p.FilterColumns, c.Name)
			p.SortColumns = append(p.SortColumns, c.Name)
		}
	}
	p.HasMore = len(set.Rows) > o.Limit
	for _, row := range set.Rows[:min(len(set.Rows), o.Limit)] {
		cells, err := dataCells(columns, set.Columns, row, true)
		if err != nil {
			return nil, err
		}
		values := make([]contract.DataCell, len(cells))
		for i, cell := range cells {
			c := cell
			values[i] = contract.DataCell{Value: &c, Text: c.Display(), Null: c.Kind == contract.Null, Truncated: c.Truncated}
		}
		p.Rows = append(p.Rows, values)
	}
	p.ReadWarning = resultWarnings(r)
	if warning := resultWarnings(probe); warning != "" && !strings.Contains(p.ReadWarning, warning) {
		p.ReadWarning = strings.TrimSpace(warning + "\n" + p.ReadWarning)
	}
	// Preserve request identity, native topology, actual returned schema, both
	// original receipts and completeness without manufacturing a row key.
	raw, err := json.Marshal(struct {
		Object       contract.ObjectRef
		Topology     *contract.TableStructure
		Probe, Query json.RawMessage
		Columns      []contract.Column
		ReturnedRows int
		Warning      string
	}{d.object, m, json.RawMessage(probe.NativeJSON), json.RawMessage(r.NativeJSON), set.Columns, len(set.Rows), p.ReadWarning})
	if err != nil {
		return nil, err
	}
	p.NativeReadJSON = string(raw)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || ctx.Err() != nil || sequence != d.pageSequence {
		return nil, contract.ErrDataConflict
	}
	d.grants = nil // Distributed IDs do not identify one physical stored record.
	p.CompletedAt = time.Now()
	p.Duration = time.Since(start)
	return p, nil
}

func (d *dataLease) distributedExport(ctx context.Context, m *contract.TableStructure, o contract.DataOptions, fields []string, sink func([]contract.StructureColumn, []contract.Cell) error) error {
	owner, err := d.auxiliary()
	if err != nil {
		return err
	}
	defer owner.Release()
	shape, probe, err := d.distributedShape(ctx, owner, m)
	if err != nil {
		return err
	}
	if warning := resultWarnings(probe); warning != "" {
		return errors.New("distributed export is incomplete: " + warning)
	}
	var original []contract.StructureColumn
	for offset := int64(0); ; offset += exportBatch {
		if offset > math.MaxInt32-exportBatch {
			return contract.ErrUnsupported
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		after, err := d.table(ctx)
		if err != nil {
			return err
		}
		if metadataSignature(m) != metadataSignature(after) {
			return contract.ErrDataConflict
		}
		q, err := selectData(shape, o, nil, offset, exportBatch)
		if err != nil {
			return err
		}
		r, err := owner.Execute(ctx, d.object.Catalog, q.sql)
		if err != nil {
			return err
		}
		if warning := resultWarnings(r); warning != "" {
			return errors.New("distributed export is incomplete: " + warning)
		}
		if len(r.Sets) != 1 || r.Truncated || len(r.Sets[0].Truncation) != 0 {
			return contract.ErrDataPage
		}
		set := r.Sets[0]
		columns, err := distributedColumns(set.Columns)
		if err != nil {
			return err
		}
		if original == nil {
			original = columns
		} else if !reflect.DeepEqual(original, columns) {
			return contract.ErrDataConflict
		}
		projection := make([]int, 0, len(columns))
		selected := make([]contract.StructureColumn, 0, len(columns))
		seen := map[string]bool{}
		if len(fields) == 0 {
			for i, c := range columns {
				projection = append(projection, i)
				selected = append(selected, c)
			}
		} else {
			for _, name := range fields {
				if seen[name] {
					return contract.ErrDataPage
				}
				seen[name] = true
				index := slices.IndexFunc(columns, func(c contract.StructureColumn) bool { return c.Name == name })
				if index < 0 {
					return contract.ErrDataPage
				}
				projection = append(projection, index)
				selected = append(selected, columns[index])
			}
		}
		for _, row := range set.Rows {
			cells, err := dataCells(columns, set.Columns, row, false)
			if err != nil {
				return err
			}
			values := make([]contract.Cell, len(projection))
			for i, index := range projection {
				values[i] = cells[index]
			}
			if err = sink(slices.Clone(selected), values); err != nil {
				return err
			}
		}
		if len(set.Rows) < exportBatch {
			return nil
		}
	}
}
