package iotdb

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataRuntime() contract.DataRuntime {
	caps := s.Capabilities()
	if s.tableDialect() {
		caps.EditableTables = true
		caps.Count = true
		caps.FieldChunks = true
	}
	return contract.DataRuntime{PageCancellationAcknowledged: true, ReserveDocument: s.ReserveDataDocument, Loader: s.load, AdvancedLoader: s.page, CountObservation: s.count, Chunk: s.chunk, Saver: s.save, TableMetadata: s.tableMetadata, TableInfo: s.tableInfo, Exporter: s.export, JSONL: s.jsonl, Capabilities: caps, NativeFieldMetadata: s.tableDialect(), EditKinds: []string{"insert", "update", "delete"}, FieldReadScopeHint: "IoTDB 字段读取原始行并检查主键；每次最多读取 1024 个字符或字节。", ReadScopeHint: "IoTDB 分页读取当前路径数据；跨页不提供一致快照。"}
}

func (s *Session) chunk(ctx context.Context, id int64, db, table, field string, ref contract.RowRef, offset int64, units int) (*contract.FieldChunk, error) {
	if id != s.ProfileID() || !s.tableDialect() {
		return nil, contract.ErrUnsupported
	}
	if offset < 0 || offset > 1<<50 || units < 1 || units > 1024 || len(ref.Columns) != len(ref.TypedValues) {
		return nil, connections.ErrInvalid
	}
	o := contract.ObjectRef{ProfileID: id, Catalog: db, Kind: "table", Name: table}
	if ref.Object.ProfileID != 0 && ref.Object != o {
		return nil, connections.ErrInvalid
	}
	columnIndex := -1
	for i, name := range ref.Columns {
		if strings.EqualFold(name, field) {
			columnIndex = i
			break
		}
	}
	if columnIndex < 0 {
		return nil, connections.ErrInvalid
	}
	snapshot := &contract.RowSnapshot{Mode: "values", Ref: ref, Columns: append([]string(nil), ref.Columns...), Original: cloneCells(ref.TypedValues)}
	keys, err := s.tablePrimaryColumns(ctx, o)
	if err != nil {
		return nil, err
	}
	row, err := s.tableReadRow(ctx, o, keys, snapshot)
	if err != nil {
		return nil, err
	}
	if columnIndex >= len(row) {
		return nil, connections.ErrInvalid
	}
	value := row[columnIndex]
	if value.Kind == contract.Null {
		return &contract.FieldChunk{Offset: offset, NextOffset: offset, Null: true}, nil
	}
	if value.Kind == contract.Binary {
		total := int64(len(value.Bytes))
		start := min(offset, total)
		end := min(start+int64(units), total)
		return &contract.FieldChunk{Text: hex.EncodeToString(value.Bytes[start:end]), Offset: offset, NextOffset: end, TotalUnits: total, Binary: true, HasMore: end < total}, nil
	}
	runes := []rune(value.Text)
	total := int64(len(runes))
	start := min(offset, total)
	end := min(start+int64(units), total)
	return &contract.FieldChunk{Text: string(runes[start:end]), Offset: offset, NextOffset: end, TotalUnits: total, HasMore: end < total}, nil
}

func (s *Session) count(ctx context.Context, id int64, db, table string) (*contract.DataCount, error) {
	if id != s.ProfileID() || !s.tableDialect() {
		return nil, contract.ErrUnsupported
	}
	o := contract.ObjectRef{ProfileID: id, Catalog: db, Kind: "table", Name: table}
	meta, err := s.resolve(ctx, id, db, table, o)
	if err != nil {
		return nil, err
	}
	q := "SELECT COUNT(*) FROM " + quoteTableIdentifier(meta.Object.Catalog) + "." + quoteTableIdentifier(meta.Object.Name)
	var set contract.ResultSet
	if err := s.withConnection(ctx, func(child context.Context, c nativeConnection) error {
		var e error
		set, e = readSet(child, c, q, nil, 0)
		return e
	}); err != nil {
		return nil, err
	}
	if len(set.Rows) != 1 || len(set.Rows[0]) != 1 {
		return nil, fmt.Errorf("IoTDB count returned an unexpected shape")
	}
	value, err := strconv.ParseInt(strings.TrimSpace(set.Rows[0][0].Text), 10, 64)
	if err != nil || value < 0 {
		return nil, fmt.Errorf("IoTDB count returned an invalid value")
	}
	return &contract.DataCount{Value: value, Label: "rows", ScopeHint: "IoTDB table count at observation time", NativeJSON: q}, nil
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
	editable := s.tableDialect() && !s.profile.IoTDBOptions.ReadOnly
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
		if editable {
			original := make([]contract.Cell, len(row))
			for i := range row {
				original[i] = row[i].Clone()
			}
			ref := contract.RowRef{Object: t.Object, Database: db, Table: table, Columns: append([]string(nil), page.Columns...), TypedValues: cloneCells(original)}
			page.RowRefs = append(page.RowRefs, &ref)
			page.RowSnapshots = append(page.RowSnapshots, &contract.RowSnapshot{Mode: "values", Original: original, Ref: ref, Columns: append([]string(nil), page.Columns...)})
		}
	}
	return page, nil
}

func cloneCells(cells []contract.Cell) []contract.Cell {
	out := make([]contract.Cell, len(cells))
	for i := range cells {
		out[i] = cells[i].Clone()
	}
	return out
}

func sameCell(a, b contract.Cell) bool {
	if a.Kind != b.Kind {
		return false
	}
	if a.Kind == contract.Binary {
		return string(a.Bytes) == string(b.Bytes)
	}
	return a.Text == b.Text
}

func tableCellLiteral(v contract.Cell) (string, error) {
	if v.Kind == contract.Null {
		return "NULL", nil
	}
	if v.Kind == contract.Binary {
		return "X'" + hex.EncodeToString(v.Bytes) + "'", nil
	}
	if v.Kind == contract.Boolean {
		if strings.EqualFold(v.Text, "true") || v.Text == "1" {
			return "TRUE", nil
		}
		if strings.EqualFold(v.Text, "false") || v.Text == "0" {
			return "FALSE", nil
		}
		return "", connections.ErrInvalid
	}
	if v.Kind == contract.DateTime {
		if parsed, err := time.Parse(time.RFC3339Nano, v.Text); err == nil {
			return strconv.FormatInt(parsed.UnixMilli(), 10), nil
		}
	}
	if v.Kind == contract.Integer || v.Kind == contract.Floating || v.Kind == contract.DateTime {
		if strings.TrimSpace(v.Text) == "" || strings.ContainsAny(v.Text, "'\r\n;") {
			return "", connections.ErrInvalid
		}
		return v.Text, nil
	}
	return "'" + strings.ReplaceAll(v.Text, "'", "''") + "'", nil
}

func dataValueCell(v contract.DataValue) contract.Cell {
	if v.Null || v.Kind == contract.Null {
		return contract.Cell{Kind: contract.Null}
	}
	return contract.Cell{Kind: v.Kind, Text: v.Text, Bytes: append([]byte(nil), v.Bytes...)}
}

func (s *Session) tablePrimaryColumns(ctx context.Context, o contract.ObjectRef) ([]string, error) {
	meta, err := s.TableMetadata(ctx, o)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, col := range meta.Columns {
		if strings.EqualFold(col.Extra, "TIME") || strings.EqualFold(col.Extra, "TAG") {
			keys = append(keys, col.Name)
		}
	}
	if len(keys) == 0 {
		return nil, contract.ErrUnsupported
	}
	return keys, nil
}

func snapshotColumn(snapshot *contract.RowSnapshot, name string) (contract.Cell, bool) {
	for i, column := range snapshot.Columns {
		if strings.EqualFold(column, name) && i < len(snapshot.Original) {
			return snapshot.Original[i], true
		}
	}
	return contract.Cell{}, false
}

func tableWhere(keys []string, snapshot *contract.RowSnapshot) (string, error) {
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		cell, ok := snapshotColumn(snapshot, key)
		if !ok || cell.Kind == contract.Null {
			return "", connections.ErrInvalid
		}
		literal, err := tableCellLiteral(cell)
		if err != nil {
			return "", err
		}
		parts = append(parts, quoteTableIdentifier(key)+" = "+literal)
	}
	return strings.Join(parts, " AND "), nil
}

func (s *Session) tableCurrentRow(ctx context.Context, o contract.ObjectRef, keys []string, snapshot *contract.RowSnapshot) ([]contract.Cell, error) {
	row, err := s.tableReadRow(ctx, o, keys, snapshot)
	if err != nil {
		return nil, err
	}
	for i := range row {
		if !sameCell(row[i], snapshot.Original[i]) {
			return nil, contract.ErrDataConflict
		}
	}
	return row, nil
}

func (s *Session) tableReadRow(ctx context.Context, o contract.ObjectRef, keys []string, snapshot *contract.RowSnapshot) ([]contract.Cell, error) {
	where, err := tableWhere(keys, snapshot)
	if err != nil {
		return nil, err
	}
	q := "SELECT * FROM " + quoteTableIdentifier(o.Catalog) + "." + quoteTableIdentifier(o.Name) + " WHERE " + where + " LIMIT 1"
	var set contract.ResultSet
	err = s.withConnection(ctx, func(child context.Context, c nativeConnection) error {
		var e error
		set, e = readSet(child, c, q, nil, 0)
		return e
	})
	if err != nil {
		return nil, err
	}
	if len(set.Rows) != 1 {
		return nil, contract.ErrDataConflict
	}
	row := make([]contract.Cell, len(snapshot.Columns))
	for i, name := range snapshot.Columns {
		for j, column := range set.Columns {
			if strings.EqualFold(name, column.Name) && j < len(set.Rows[0]) {
				row[i] = set.Rows[0][j]
				break
			}
		}
	}
	return row, nil
}

func (s *Session) save(ctx context.Context, id int64, db, table string, edits []contract.DataEdit) (*contract.DataEditResult, error) {
	if id != s.ProfileID() || !s.tableDialect() {
		return nil, contract.ErrUnsupported
	}
	if s.profile.IoTDBOptions.ReadOnly {
		return nil, contract.ErrUnsupported
	}
	if len(edits) != 1 {
		return nil, contract.ErrUnsupported
	}
	o := contract.ObjectRef{ProfileID: id, Catalog: db, Kind: "table", Name: table}
	if err := s.checkObject(o); err != nil {
		return nil, err
	}
	keys, err := s.tablePrimaryColumns(ctx, o)
	if err != nil {
		return nil, err
	}
	meta, err := s.TableMetadata(ctx, o)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(meta.Columns))
	for _, column := range meta.Columns {
		known[strings.ToLower(column.Name)] = true
	}
	edit := edits[0]
	result := &contract.DataEditResult{CommitConfirmed: true, RefreshRequired: true}
	if edit.Kind == "delete" || edit.Kind == "update" {
		if edit.Original == nil || len(edit.Original.Original) != len(edit.Original.Columns) {
			return nil, connections.ErrInvalid
		}
		if _, err = s.tableCurrentRow(ctx, o, keys, edit.Original); err != nil {
			result.CommitConfirmed = false
			return result, err
		}
	}
	if edit.Kind != "insert" && edit.Kind != "update" && edit.Kind != "delete" {
		return nil, contract.ErrUnsupported
	}
	if edit.Kind == "delete" {
		where, e := tableWhere(keys, edit.Original)
		if e != nil {
			return nil, e
		}
		q := "DELETE FROM " + quoteTableIdentifier(db) + "." + quoteTableIdentifier(table) + " WHERE " + where
		if err = s.executeTableMutation(ctx, q); err != nil {
			result.CommitConfirmed = false
			return result, err
		}
		result.Applied = 1
		result.Outcomes = []contract.DataEditOutcome{{Kind: "delete", Original: edit.Original}}
		return result, nil
	}
	values := map[string]contract.Cell{}
	if edit.Kind == "update" {
		for i, column := range edit.Original.Columns {
			if !known[strings.ToLower(column)] {
				return nil, connections.ErrInvalid
			}
			values[column] = edit.Original.Original[i]
		}
		for column, value := range edit.Values {
			if !known[strings.ToLower(column)] {
				return nil, connections.ErrInvalid
			}
			if isTableKey(keys, column) {
				return nil, contract.ErrUnsupported
			}
			cell := dataValueCell(value)
			if cell.Kind == contract.Null {
				return nil, contract.ErrUnsupported
			}
			values[column] = cell
		}
	} else {
		for column, value := range edit.Values {
			if !known[strings.ToLower(column)] {
				return nil, connections.ErrInvalid
			}
			cell := dataValueCell(value)
			if cell.Kind == contract.Null {
				continue
			}
			values[column] = cell
		}
	}
	for _, key := range keys {
		if cell, ok := values[key]; !ok || cell.Kind == contract.Null {
			return nil, connections.ErrInvalid
		}
	}
	columns := make([]string, 0, len(values))
	for column := range values {
		if !validName(column) {
			return nil, connections.ErrInvalid
		}
		columns = append(columns, column)
	}
	// Keep server metadata order stable in the native request and receipt.
	ordered := columns[:0]
	for _, col := range meta.Columns {
		if _, ok := values[col.Name]; ok {
			ordered = append(ordered, col.Name)
		}
	}
	columns = ordered
	literals := make([]string, 0, len(columns))
	for _, column := range columns {
		literal, e := tableCellLiteral(values[column])
		if e != nil {
			return nil, e
		}
		literals = append(literals, literal)
	}
	q := "INSERT INTO " + quoteTableIdentifier(db) + "." + quoteTableIdentifier(table) + " (" + strings.Join(mapQuote(columns), ",") + ") VALUES (" + strings.Join(literals, ",") + ")"
	if err = s.executeTableMutation(ctx, q); err != nil {
		result.CommitConfirmed = false
		return result, err
	}
	result.Applied = 1
	postColumns := metaColumnNames(meta)
	post := &contract.RowSnapshot{Mode: "values", Ref: contract.RowRef{Object: o, Database: db, Table: table, Columns: append([]string(nil), postColumns...)}, Columns: postColumns, Original: make([]contract.Cell, len(meta.Columns))}
	for i, column := range meta.Columns {
		post.Original[i] = values[column.Name]
		if post.Original[i].Kind == "" {
			post.Original[i] = contract.Cell{Kind: contract.Null}
		}
	}
	saved, readErr := s.tableReadRow(ctx, o, keys, post)
	if readErr != nil {
		result.CommitConfirmed = false
		result.CommitUncertain = true
		return result, errors.Join(contract.ErrDataCommitUncertain, readErr)
	}
	post.Original = saved
	post.Ref.TypedValues = cloneCells(saved)
	result.Outcomes = []contract.DataEditOutcome{{Kind: edit.Kind, Original: edit.Original, Saved: post, PreviewColumns: append([]string(nil), post.Columns...), Previews: snapshotPreviews(post)}}
	return result, nil
}

func isTableKey(keys []string, column string) bool {
	for _, key := range keys {
		if strings.EqualFold(key, column) {
			return true
		}
	}
	return false
}

func metaColumnNames(meta *contract.TableStructure) []string {
	out := make([]string, len(meta.Columns))
	for i := range meta.Columns {
		out[i] = meta.Columns[i].Name
	}
	return out
}

func snapshotPreviews(snapshot *contract.RowSnapshot) []contract.DataCell {
	if snapshot == nil {
		return nil
	}
	out := make([]contract.DataCell, len(snapshot.Original))
	for i := range snapshot.Original {
		cell := snapshot.Original[i].Clone()
		out[i] = contract.DataCell{Value: &cell, Text: cell.Display(), Null: cell.Kind == contract.Null}
	}
	return out
}

func mapQuote(values []string) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = quoteTableIdentifier(value)
	}
	return out
}

func (s *Session) executeTableMutation(ctx context.Context, query string) error {
	return s.withConnection(ctx, func(child context.Context, c nativeConnection) error {
		set, err := readSet(child, c, query, nil, 0)
		_ = set
		return err
	})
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
