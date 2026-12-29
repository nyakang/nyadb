package iotdb

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/apache/iotdb-client-go/v2/client"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func validName(name string) bool {
	return name != "" && len(name) <= 2048 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0 && !strings.ContainsAny(name, "`\r\n")
}
func validPath(path string) bool {
	if !validName(path) || strings.ContainsAny(path, " ;,'\"") || strings.HasPrefix(path, ".") || strings.HasSuffix(path, ".") {
		return false
	}
	for _, p := range strings.Split(path, ".") {
		if p == "" {
			return false
		}
	}
	return true
}

func (s *Session) tableDialect() bool { return s.profile.IoTDBOptions.Dialect == "table" }

func quoteTableIdentifier(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

func resultText(set contract.ResultSet, row []contract.Cell, names ...string) string {
	for _, name := range names {
		for i, column := range set.Columns {
			if strings.EqualFold(column.Name, name) && i < len(row) && row[i].Kind != contract.Null {
				return row[i].Text
			}
		}
	}
	return ""
}
func valueKind(typ string) contract.CellKind {
	switch strings.ToUpper(typ) {
	case "BOOLEAN":
		return contract.Boolean
	case "INT32", "INT64":
		return contract.Integer
	case "FLOAT", "DOUBLE":
		return contract.Floating
	case "TIMESTAMP", "DATE":
		return contract.DateTime
	case "BLOB":
		return contract.Binary
	default:
		return contract.Text
	}
}

func cellFromObject(v interface{}, typ string) contract.Cell {
	if v == nil {
		return contract.Cell{Kind: contract.Null}
	}
	switch x := v.(type) {
	case bool:
		return contract.Cell{Kind: contract.Boolean, Text: fmt.Sprint(x)}
	case int8, int16, int32, int64, int, uint8, uint16, uint32, uint64, uint, float32, float64:
		k := valueKind(typ)
		return contract.Cell{Kind: k, Text: fmt.Sprint(x)}
	case string:
		return contract.Cell{Kind: valueKind(typ), Text: x}
	case []byte:
		return contract.Cell{Kind: contract.Binary, Bytes: append([]byte(nil), x...)}
	case *client.Binary:
		if x == nil {
			return contract.Cell{Kind: contract.Null}
		}
		return contract.Cell{Kind: contract.Binary, Bytes: append([]byte(nil), x.GetValues()...)}
	case time.Time:
		return contract.Cell{Kind: contract.DateTime, Text: x.Format(time.RFC3339Nano)}
	default:
		return contract.Cell{Kind: valueKind(typ), Text: fmt.Sprint(x)}
	}
}

func readSet(ctx context.Context, c nativeConnection, sql string, sink func(int, []contract.Column, []contract.Cell) error, index int) (contract.ResultSet, error) {
	if ctx == nil {
		return contract.ResultSet{}, connections.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return contract.ResultSet{}, err
	}
	ds, err := c.ExecuteStatementWithContext(ctx, sql)
	if err != nil {
		return contract.ResultSet{}, err
	}
	if ds == nil {
		return contract.ResultSet{}, nil
	}
	defer ds.Close()
	names, types := ds.GetColumnNames(), ds.GetColumnTypes()
	set := contract.ResultSet{Columns: make([]contract.Column, len(names))}
	for i, name := range names {
		typ := "TEXT"
		if i < len(types) {
			typ = types[i]
		}
		if strings.EqualFold(name, "Time") {
			typ = "TIMESTAMP"
		}
		set.Columns[i] = contract.Column{Name: name, DatabaseType: typ, Nullable: true}
	}
	for {
		if err := ctx.Err(); err != nil {
			return set, err
		}
		has, e := ds.Next()
		if e != nil {
			return set, e
		}
		if !has {
			break
		}
		row := make([]contract.Cell, len(names))
		for i, name := range names {
			null, ne := ds.IsNull(name)
			if ne != nil {
				return set, ne
			}
			if null {
				row[i] = contract.Cell{Kind: contract.Null}
				continue
			}
			// IoTDB's tree-model result set has an implicit timestamp column
			// and its positional API is one-based. Name-based access preserves
			// the server's mapping for both tree queries and SHOW statements.
			v, e := ds.GetObject(name)
			if e != nil {
				return set, e
			}
			typ := "TEXT"
			if i < len(types) {
				typ = types[i]
			}
			if strings.EqualFold(name, "Time") {
				typ = "TIMESTAMP"
			}
			row[i] = cellFromObject(v, typ)
		}
		if sink != nil {
			if e := sink(index, set.Columns, row); e != nil {
				return set, e
			}
		} else {
			set.Rows = append(set.Rows, row)
		}
		if sink == nil && len(set.Rows) > 100000 {
			return set, contract.ErrUnsupported
		}
	}
	return set, nil
}

func (s *Session) Namespace(catalog string) contract.NamespaceRef {
	return contract.NamespaceRef{ProfileID: s.ProfileID(), Catalog: catalog}
}
func (s *Session) checkNamespace(n contract.NamespaceRef) error {
	if !s.Alive() {
		return contract.ErrRevoked
	}
	if n.ProfileID != s.ProfileID() || n.Schema != "" || !validPath(n.Catalog) {
		return connections.ErrInvalid
	}
	return nil
}
func (s *Session) checkObject(o contract.ObjectRef) error {
	if err := s.checkNamespace(o.Namespace()); err != nil {
		return err
	}
	if !validPath(o.Name) || !strings.EqualFold(o.Kind, "TIMESERIES") && !strings.EqualFold(o.Kind, "DEVICE") && !strings.EqualFold(o.Kind, "TABLE") {
		return contract.ErrUnsupported
	}
	return nil
}

func (s *Session) Namespaces(ctx context.Context) (result []contract.Namespace, err error) {
	err = s.withConnection(ctx, func(child context.Context, c nativeConnection) error {
		set, e := readSet(child, c, "SHOW DATABASES", nil, 0)
		if e != nil {
			return e
		}
		seen := map[string]bool{}
		for _, row := range set.Rows {
			if len(row) == 0 || !validPath(row[0].Text) || seen[row[0].Text] {
				continue
			}
			seen[row[0].Text] = true
			result = append(result, contract.Namespace{Ref: s.Namespace(row[0].Text), Label: row[0].Text})
		}
		if len(result) == 0 {
			result = append(result, contract.Namespace{Ref: s.Namespace("root"), Label: "root"})
		}
		return nil
	})
	return
}

func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) (result []contract.DBObject, err error) {
	if err = s.checkNamespace(n); err != nil {
		return nil, err
	}
	err = s.withConnection(ctx, func(child context.Context, c nativeConnection) error {
		if s.tableDialect() {
			set, e := readSet(child, c, "SHOW TABLES DETAILS FROM "+quoteTableIdentifier(n.Catalog), nil, 0)
			if e != nil {
				set, e = readSet(child, c, "SHOW TABLES FROM "+quoteTableIdentifier(n.Catalog), nil, 0)
			}
			if e != nil {
				return e
			}
			seen := map[string]bool{}
			for _, row := range set.Rows {
				if len(row) == 0 || !validName(row[0].Text) || seen[row[0].Text] {
					continue
				}
				seen[row[0].Text] = true
				result = append(result, contract.DBObject{Ref: n.Object("table", row[0].Text), Name: row[0].Text, Kind: "表", Engine: "Apache IoTDB"})
			}
			return nil
		}
		set, e := readSet(child, c, "SHOW TIMESERIES "+n.Catalog+".**", nil, 0)
		if e != nil {
			return e
		}
		seen := map[string]bool{}
		for _, row := range set.Rows {
			if len(row) == 0 || !validPath(row[0].Text) {
				continue
			}
			path := row[0].Text
			parts := strings.Split(path, ".")
			if len(parts) > 1 {
				path = strings.Join(parts[:len(parts)-1], ".")
			}
			if seen[path] {
				continue
			}
			seen[path] = true
			result = append(result, contract.DBObject{Ref: n.Object("device", path), Name: path, Kind: "表", Engine: "Apache IoTDB"})
		}
		return nil
	})
	return
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if err := s.checkObject(o); err != nil {
		return nil, err
	}
	definition := "SELECT * FROM " + o.Name
	if s.tableDialect() && o.Kind == "table" {
		definition = "SELECT * FROM " + quoteTableIdentifier(o.Catalog) + "." + quoteTableIdentifier(o.Name)
	}
	structure := &contract.TableStructure{Object: o, Database: o.Catalog, Name: o.Name, Kind: o.Kind, Engine: "Apache IoTDB", Editable: false, Definition: definition}
	err := s.withConnection(ctx, func(child context.Context, c nativeConnection) error {
		var set contract.ResultSet
		var e error
		if s.tableDialect() {
			qualified := quoteTableIdentifier(o.Catalog) + "." + quoteTableIdentifier(o.Name)
			set, e = readSet(child, c, "DESC "+qualified+" DETAILS", nil, 0)
			if e != nil {
				set, e = readSet(child, c, "DESC "+qualified, nil, 0)
			}
		} else {
			set, e = readSet(child, c, "SELECT * FROM "+o.Name+" LIMIT 1", nil, 0)
			if e != nil {
				set, e = readSet(child, c, "SHOW TIMESERIES "+o.Name, nil, 0)
			}
		}
		if e != nil {
			return e
		}
		if s.tableDialect() {
			for i, row := range set.Rows {
				name := resultText(set, row, "ColumnName", "column_name")
				if name == "" {
					continue
				}
				typ := resultText(set, row, "DataType", "datatype")
				if typ == "" {
					typ = "TEXT"
				}
				category := strings.ToUpper(resultText(set, row, "Category", "category"))
				structure.Columns = append(structure.Columns, contract.StructureColumn{Name: name, Type: typ, DataType: typ, Position: int64(i + 1), Nullable: category != "TIME" && category != "TAG", ValueKind: valueKind(typ), Extra: category, Comment: resultText(set, row, "Comment", "comment")})
			}
			if len(structure.Columns) > 0 {
				return nil
			}
		}
		for i, col := range set.Columns {
			name := col.Name
			typ := col.DatabaseType
			if typ == "" {
				typ = "TEXT"
			}
			structure.Columns = append(structure.Columns, contract.StructureColumn{Name: name, Type: typ, DataType: typ, Position: int64(i + 1), Nullable: true, ValueKind: valueKind(typ)})
		}
		if len(structure.Columns) == 0 {
			structure.Columns = append(structure.Columns, contract.StructureColumn{Name: o.Name, Type: "TEXT", DataType: "TEXT", Position: 1, Nullable: true, ValueKind: contract.Text})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return structure, nil
}
