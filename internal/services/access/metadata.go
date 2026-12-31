package access

import (
	"context"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	var names []struct{ Name string }
	if err := s.read(ctx, "list_databases", map[string]string{}, &names); err != nil {
		return nil, err
	}
	if len(names) != 1 || names[0].Name != s.Catalog() {
		return nil, agentbridge.ErrProtocol
	}
	return []contract.Namespace{{Ref: s.Namespace(""), Label: s.Catalog()}}, nil
}

func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if n != s.Namespace("") {
		return nil, connections.ErrInvalid
	}
	var items []struct {
		Name, Comment string
		Type          string `json:"object_type"`
	}
	if err := s.read(ctx, "list_objects", map[string]string{"schema": ""}, &items); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := make([]contract.DBObject, 0, len(items))
	for _, item := range items {
		if !sqltext.ValidName(item.Name) || seen[item.Name] {
			return nil, agentbridge.ErrProtocol
		}
		seen[item.Name] = true
		label := map[string]string{"TABLE": "表", "VIEW": "视图"}[item.Type]
		if label == "" {
			return nil, contract.ErrUnsupported
		}
		out = append(out, contract.DBObject{Ref: n.Object(strings.ToLower(item.Type), item.Name), Name: item.Name, Engine: "Access", Kind: label, Comment: item.Comment})
	}
	return out, nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if o.Namespace() != s.Namespace("") || !sqltext.ValidName(o.Name) || o.Kind != "table" && o.Kind != "view" {
		return nil, connections.ErrInvalid
	}
	objects, err := s.Browse(ctx, o.Namespace())
	if err != nil {
		return nil, err
	}
	t := &contract.TableStructure{Object: o, Database: o.Catalog, Name: o.Name, Engine: "Access"}
	for _, obj := range objects {
		if obj.Ref == o {
			t.Kind = obj.Kind
			break
		}
	}
	if t.Kind == "" {
		return nil, connections.ErrNotFound
	}
	return s.describe(ctx, t)
}

func (s *Session) describe(ctx context.Context, t *contract.TableStructure) (*contract.TableStructure, error) {
	o := t.Object
	params := map[string]string{"schema": "", "table": o.Name}
	var columns []struct {
		Name, Comment string
		Type          string  `json:"data_type"`
		Default       *string `json:"column_default"`
		Primary       *bool   `json:"is_primary_key"`
		Nullable      *bool   `json:"is_nullable"`
		Length        *int64  `json:"character_maximum_length"`
		Precision     *int64  `json:"numeric_precision"`
		Scale         *int64  `json:"numeric_scale"`
	}
	if err := s.read(ctx, "get_columns", params, &columns); err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		return nil, connections.ErrNotFound
	}
	seen := map[string]bool{}
	for i, c := range columns {
		if !sqltext.ValidName(c.Name) || seen[c.Name] || c.Type == "" || c.Primary == nil || c.Nullable == nil {
			return nil, agentbridge.ErrProtocol
		}
		seen[c.Name] = true
		col := contract.StructureColumn{Position: int64(i + 1), Name: c.Name, DataType: c.Type, Type: c.Type, Default: c.Default, Comment: c.Comment, Nullable: *c.Nullable}
		switch c.Type {
		case "VARCHAR", "CHAR", "LONGVARCHAR":
			col.CharacterMaxLength = c.Length
		case "DECIMAL", "NUMERIC", "INTEGER", "BIGINT", "SMALLINT", "DOUBLE", "REAL":
			col.NumericPrecision, col.NumericScale = c.Precision, c.Scale
		}
		if *c.Primary {
			col.Key = "PRI"
		}
		t.Columns = append(t.Columns, col)
	}
	if o.Kind == "view" {
		return t, nil
	}
	var indexes []struct {
		Name    string
		Columns []string
		Unique  *bool  `json:"is_unique"`
		Type    string `json:"index_type"`
	}
	if err := s.read(ctx, "list_indexes", params, &indexes); err != nil {
		return nil, err
	}
	for _, idx := range indexes {
		if idx.Unique == nil || idx.Name == "" || len(idx.Columns) == 0 {
			return nil, agentbridge.ErrProtocol
		}
		index := contract.StructureIndex{Name: idx.Name, Type: idx.Type, Unique: *idx.Unique}
		for i, name := range idx.Columns {
			if !seen[name] {
				return nil, contract.ErrUnsupported
			}
			index.Columns = append(index.Columns, contract.StructureIndexColumn{Name: name, Position: int64(i + 1)})
		}
		t.Indexes = append(t.Indexes, index)
	}
	if err := s.read(ctx, "get_table_ddl", params, &t.Definition); err != nil {
		return nil, err
	}
	return t, nil
}

var _ contract.MetadataProvider = (*Session)(nil)
