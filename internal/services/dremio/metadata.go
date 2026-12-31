package dremio

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/jdbcplugin"
)

func quote(name string) string   { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
func literal(name string) string { return "'" + strings.ReplaceAll(name, "'", "''") + "'" }

// A flattened dotted schema cannot safely distinguish folder boundaries
// from a literal dot in a name. Only issue USE for unambiguous roots.
func validSchema(schema string) bool {
	return utf8.ValidString(schema) && sqltext.ValidName(schema) && !strings.Contains(schema, ".")
}

func (s *Session) Namespace(schema string) contract.NamespaceRef {
	return contract.NamespaceRef{ProfileID: s.id, Catalog: "DREMIO", Schema: schema}
}

func (s *Session) read(ctx context.Context, sql string, columns int) ([][]contract.Cell, error) {
	set, err := s.generated(ctx, sql)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != columns {
		return nil, jdbcplugin.ErrProtocol
	}
	for _, row := range set.Rows {
		for _, v := range row {
			if v.Kind != contract.Text || !sqltext.ValidName(v.Text) {
				return nil, jdbcplugin.ErrProtocol
			}
		}
	}
	return set.Rows, nil
}

func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	rows, err := s.read(ctx, `SELECT SCHEMA_NAME FROM "INFORMATION_SCHEMA"."SCHEMATA" ORDER BY SCHEMA_NAME`, 1)
	if err != nil {
		return nil, err
	}
	out := make([]contract.Namespace, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		name := row[0].Text
		if seen[name] {
			return nil, jdbcplugin.ErrProtocol
		}
		seen[name] = true
		out = append(out, contract.Namespace{Ref: s.Namespace(name), Label: name})
	}
	return out, nil
}

func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if n != s.Namespace(n.Schema) || !sqltext.ValidName(n.Schema) || !utf8.ValidString(n.Schema) {
		return nil, connections.ErrInvalid
	}
	rows, err := s.read(ctx, `SELECT TABLE_CATALOG,TABLE_SCHEMA,TABLE_NAME,TABLE_TYPE FROM "INFORMATION_SCHEMA"."TABLES" WHERE TABLE_SCHEMA=`+literal(n.Schema)+" ORDER BY TABLE_NAME", 4)
	if err != nil {
		return nil, err
	}
	out := make([]contract.DBObject, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		name := row[2].Text
		if row[0].Text != n.Catalog || row[1].Text != n.Schema || seen[name] {
			return nil, jdbcplugin.ErrProtocol
		}
		seen[name] = true
		kind, label := "table", "表"
		switch row[3].Text {
		case "TABLE", "SYSTEM_TABLE":
		case "VIEW":
			kind, label = "view", "视图"
		default:
			return nil, contract.ErrUnsupported
		}
		out = append(out, contract.DBObject{Ref: n.Object(kind, name), Name: name, Kind: label, Engine: "Dremio"})
	}
	return out, nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if o.Kind != "table" && o.Kind != "view" {
		return nil, connections.ErrInvalid
	}
	return s.structure(ctx, o)
}

func (s *Session) structure(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if !sqltext.ValidName(o.Name) || !utf8.ValidString(o.Name) {
		return nil, connections.ErrInvalid
	}
	objects, err := s.Browse(ctx, o.Namespace())
	if err != nil {
		return nil, err
	}
	t := &contract.TableStructure{Object: o, Database: o.Schema, Name: o.Name, Engine: "Dremio"}
	for _, obj := range objects {
		if obj.Ref == o || o.Kind == "" && obj.Name == o.Name {
			t.Object = obj.Ref
			t.Kind = obj.Kind
			break
		}
	}
	if t.Kind == "" {
		return nil, connections.ErrNotFound
	}
	rows, err := s.read(ctx, `SELECT TABLE_CATALOG,TABLE_SCHEMA,TABLE_NAME,COLUMN_NAME,DATA_TYPE,IS_NULLABLE FROM "INFORMATION_SCHEMA"."COLUMNS" WHERE TABLE_SCHEMA=`+literal(o.Schema)+" AND TABLE_NAME="+literal(o.Name)+" ORDER BY ORDINAL_POSITION", 6)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, connections.ErrNotFound
	}
	seen := map[string]bool{}
	for i, row := range rows {
		name, typ, nullable := row[3].Text, row[4].Text, row[5].Text
		if row[0].Text != o.Catalog || row[1].Text != o.Schema || row[2].Text != o.Name || seen[name] || nullable != "YES" && nullable != "NO" {
			return nil, jdbcplugin.ErrProtocol
		}
		seen[name] = true
		t.Columns = append(t.Columns, contract.StructureColumn{Name: name, Type: typ, DataType: typ, Position: int64(i + 1), Nullable: nullable == "YES"})
	}
	return t, nil
}

var _ contract.MetadataProvider = (*Session)(nil)

func (s *Session) generated(ctx context.Context, sql string) (*contract.ResultSet, error) {
	q := s.metadata
	q.ops.Lock()
	defer q.ops.Unlock()
	child, done := q.request(ctx)
	defer done()
	if err := q.connect(child); err != nil {
		return nil, err
	}
	set, _, err := q.run(child, sql)
	if err != nil {
		return nil, err
	}
	if len(set.Truncation) > 0 {
		return nil, jdbcplugin.ErrLimit
	}
	return set, nil
}
