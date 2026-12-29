package iotdb

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataRuntime() contract.DataRuntime {
	return contract.DataRuntime{PageCancellationAcknowledged: true, ReserveDocument: s.ReserveDataDocument, Loader: s.load, AdvancedLoader: s.page, TableMetadata: s.tableMetadata, TableInfo: s.tableInfo, Exporter: s.export, JSONL: s.jsonl, Capabilities: s.Capabilities(), ReadScopeHint: "IoTDB 分页读取当前路径数据；跨页不提供一致快照。"}
}
func (s *Session) tableMetadata(ctx context.Context, id int64, db, table string) (*contract.TableStructure, error) {
	return s.TableMetadata(ctx, contract.ObjectRef{ProfileID: id, Catalog: db, Kind: "timeseries", Name: table})
}
func (s *Session) resolve(ctx context.Context, id int64, db, table string, o contract.ObjectRef) (*contract.TableStructure, error) {
	if o.ProfileID != 0 {
		if o.ProfileID != id || o.Catalog != db || o.Name != table {
			return nil, connections.ErrInvalid
		}
		return s.TableMetadata(ctx, o)
	}
	return s.tableMetadata(ctx, id, db, table)
}
func dataQuery(t *contract.TableStructure, o contract.DataOptions, paged bool) (string, error) {
	if o.UseKeyset || o.After != nil || o.Condition != nil || len(o.Filters) > 0 || len(o.Sorts) > 0 || o.FilterColumn != "" || o.SortColumn != "" {
		return "", contract.ErrUnsupported
	}
	if !validPath(t.Name) || o.Offset < 0 || paged && (o.Limit < 1 || o.Limit > 10000) {
		return "", connections.ErrInvalid
	}
	q := "SELECT * FROM " + t.Name
	if strings.EqualFold(t.Engine, "Apache IoTDB") {
		// Table-model objects use a qualified SQL identifier. Tree devices keep
		// their dotted path unchanged.
		if strings.Contains(t.Object.Name, `"`) || strings.Contains(t.Object.Catalog, `"`) {
			return "", connections.ErrInvalid
		}
		if t.Object.Kind == "table" {
			q = "SELECT * FROM " + quoteTableIdentifier(t.Object.Catalog) + "." + quoteTableIdentifier(t.Object.Name)
		}
	}
	if paged {
		q += " LIMIT " + strconv.Itoa(o.Limit+1) + " OFFSET " + strconv.FormatInt(o.Offset, 10)
	}
	return q, nil
}
func (s *Session) load(ctx context.Context, id int64, db, table string, offset int64, limit int) (*contract.DataPage, error) {
	return s.page(ctx, id, db, table, contract.DataOptions{Offset: offset, Limit: limit})
}
func (s *Session) page(ctx context.Context, id int64, db, table string, o contract.DataOptions) (*contract.DataPage, error) {
	start := time.Now()
	t, err := s.resolve(ctx, id, db, table, o.Object)
	if err != nil {
		return nil, err
	}
	q, err := dataQuery(t, o, true)
	if err != nil {
		return nil, err
	}
	var set contract.ResultSet
	err = s.withConnection(ctx, func(child context.Context, c nativeConnection) error {
		var e error
		set, e = readSet(child, c, q, nil, 0)
		return e
	})
	if err != nil {
		return nil, err
	}
	editable := false
	page := &contract.DataPage{Database: db, Table: table, Offset: o.Offset, Limit: o.Limit, Editable: &editable, Object: t.Object, LiveRead: true, PagingMode: "offset", QuerySQL: q, CompletedAt: time.Now(), Duration: time.Since(start)}
	page.HasMore = len(set.Rows) > o.Limit
	if page.HasMore {
		set.Rows = set.Rows[:o.Limit]
	}
	for _, c := range set.Columns {
		page.Columns = append(page.Columns, c.Name)
		page.ColumnKinds = append(page.ColumnKinds, c.DatabaseType)
	}
	if len(t.Columns) == len(set.Columns) {
		page.ColumnMetadata = append(page.ColumnMetadata, t.Columns...)
	} else {
		for i, c := range set.Columns {
			page.ColumnMetadata = append(page.ColumnMetadata, contract.StructureColumn{Name: c.Name, Type: c.DatabaseType, DataType: c.DatabaseType, Position: int64(i + 1), Nullable: true, ValueKind: valueKind(c.DatabaseType)})
		}
	}
	for _, row := range set.Rows {
		cells := make([]contract.DataCell, len(row))
		for i, v := range row {
			copy := v.Clone()
			cells[i] = contract.DataCell{Value: &copy, Text: v.Display(), Null: v.Kind == contract.Null, Truncated: v.Truncated}
		}
		page.Rows = append(page.Rows, cells)
	}
	return page, nil
}
func (s *Session) tableInfo(ctx context.Context, id int64, db, table string) (*contract.TableInfo, error) {
	t, err := s.tableMetadata(ctx, id, db, table)
	if err != nil {
		return nil, err
	}
	return &contract.TableInfo{Database: db, Name: table, Kind: t.Kind, Engine: "Apache IoTDB"}, nil
}
func (s *Session) export(ctx context.Context, id int64, db, table string, o contract.DataOptions, columns []string, sink func([]contract.DataValue) error) error {
	if sink == nil {
		return connections.ErrInvalid
	}
	t, err := s.resolve(ctx, id, db, table, o.Object)
	if err != nil {
		return err
	}
	q, err := dataQuery(t, o, false)
	if err != nil {
		return err
	}
	if len(columns) > 0 {
		fields := make([]string, len(columns))
		for i, name := range columns {
			if name == "Time" {
				fields[i] = "Time"
				continue
			}
			if strings.Contains(name, ".") {
				name = name[strings.LastIndex(name, ".")+1:]
			}
			if !validName(name) || strings.ContainsAny(name, "`'\" ") {
				return connections.ErrInvalid
			}
			fields[i] = name
		}
		q = "SELECT " + strings.Join(fields, ",") + " FROM " + t.Name
	}
	if t.Object.Kind == "table" {
		if at := strings.LastIndex(q, " FROM "); at >= 0 {
			q = q[:at+len(" FROM ")] + quoteTableIdentifier(t.Object.Catalog) + "." + quoteTableIdentifier(t.Object.Name)
		}
	}
	return s.withConnection(ctx, func(child context.Context, c nativeConnection) error {
		_, e := readSet(child, c, q, func(_ int, _ []contract.Column, row []contract.Cell) error {
			values := make([]contract.DataValue, len(row))
			for i, v := range row {
				values[i] = contract.DataValue{Kind: v.Kind, Text: v.Text, Bytes: v.Bytes, Null: v.Kind == contract.Null, Binary: v.Kind == contract.Binary}
			}
			return sink(values)
		}, 0)
		return e
	})
}
func (s *Session) jsonl(ctx context.Context, o contract.ObjectRef, writer io.Writer) error {
	if writer == nil {
		return connections.ErrInvalid
	}
	enc := json.NewEncoder(writer)
	return s.export(ctx, o.ProfileID, o.Catalog, o.Name, contract.DataOptions{Object: o}, nil, func(values []contract.DataValue) error {
		row := make([]contract.Cell, len(values))
		for i, v := range values {
			row[i] = contract.Cell{Kind: v.Kind, Text: v.Text, Bytes: v.Bytes}
		}
		return enc.Encode(row)
	})
}
