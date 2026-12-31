package iris

import (
	"context"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	var names []string
	if err := s.read(ctx, "list_schemas", map[string]string{}, &names); err != nil {
		return nil, err
	}
	out := make([]contract.Namespace, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		if !sqltext.ValidName(name) || seen[name] {
			return nil, agentbridge.ErrProtocol
		}
		seen[name] = true
		out = append(out, contract.Namespace{Ref: s.Namespace(name), Label: name})
	}
	return out, nil
}

func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if n != s.Namespace(n.Schema) || !sqltext.ValidName(n.Schema) {
		return nil, connections.ErrInvalid
	}
	var items []struct {
		Name, Schema, Comment string
		Type                  string `json:"object_type"`
	}
	if err := s.read(ctx, "list_objects", map[string]string{"schema": n.Schema}, &items); err != nil {
		return nil, err
	}
	out := make([]contract.DBObject, 0, len(items))
	seen := map[contract.ObjectRef]int{}
	for _, item := range items {
		if item.Schema != n.Schema || !sqltext.ValidName(item.Name) {
			return nil, agentbridge.ErrProtocol
		}
		var label string
		switch item.Type {
		case "TABLE":
			label = "表"
		case "VIEW":
			label = "视图"
		case "PROCEDURE":
			label = "存储过程"
		default:
			return nil, contract.ErrUnsupported
		}
		ref := n.Object(strings.ToLower(item.Type), item.Name)
		if i, ok := seen[ref]; ok {
			if ref.Kind != "procedure" {
				return nil, agentbridge.ErrProtocol
			}
			out[i].Status = "unsupported_overload"
			continue
		}
		seen[ref] = len(out)
		out = append(out, contract.DBObject{Ref: ref, Name: item.Name, Kind: label, Engine: "InterSystems IRIS", Comment: item.Comment})
	}
	return out, nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if o.Namespace() != s.Namespace(o.Schema) || !sqltext.ValidName(o.Schema) || !sqltext.ValidName(o.Name) {
		return nil, connections.ErrInvalid
	}
	if o.Kind != "table" && o.Kind != "view" {
		return nil, contract.ErrUnsupported
	}
	if _, err := s.dataObject(ctx, o.ProfileID, o.Schema, o.Name, o); err != nil {
		return nil, err
	}
	return s.structure(ctx, o)
}

func (s *Session) columns(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	params := map[string]string{"schema": o.Schema, "table": o.Name}
	var columns []struct {
		Name, Comment, Extra string
		Type                 string  `json:"data_type"`
		Default              *string `json:"column_default"`
		Nullable             *bool   `json:"is_nullable"`
		Primary              *bool   `json:"is_primary_key"`
		Length               *int64  `json:"character_maximum_length"`
		Precision            *int64  `json:"numeric_precision"`
		Scale                *int64  `json:"numeric_scale"`
	}
	if err := s.read(ctx, "get_columns", params, &columns); err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		return nil, connections.ErrNotFound
	}
	t := &contract.TableStructure{Object: o, Database: o.Schema, Name: o.Name, Engine: "InterSystems IRIS", Kind: "表"}
	seen := map[string]bool{}
	for i, c := range columns {
		if !sqltext.ValidName(c.Name) || seen[c.Name] || c.Nullable == nil || c.Primary == nil || c.Type == "" {
			return nil, agentbridge.ErrProtocol
		}
		seen[c.Name] = true
		col := contract.StructureColumn{Name: c.Name, Position: int64(i + 1), Type: c.Type, DataType: c.Type, Nullable: *c.Nullable, Default: c.Default, Extra: c.Extra, Generated: strings.EqualFold(c.Extra, "identity"), Comment: c.Comment, NumericPrecision: c.Precision, NumericScale: c.Scale, CharacterMaxLength: c.Length}
		if *c.Primary {
			col.Key = "PRI"
		}
		t.Columns = append(t.Columns, col)
	}
	if o.Kind == "view" {
		t.Kind = "视图"
	}
	return t, nil
}

func (s *Session) structure(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	t, err := s.columns(ctx, o)
	if err != nil {
		return nil, err
	}
	if o.Kind == "view" {
		// ConfiguredJdbcAgent has no get_object_source implementation for IRIS.
		set, err := s.dataQuery(ctx, "SELECT VIEW_DEFINITION FROM INFORMATION_SCHEMA.VIEWS WHERE TABLE_SCHEMA="+literal(o.Schema)+" AND TABLE_NAME="+literal(o.Name), 1)
		if err != nil {
			return nil, err
		}
		if len(set.Rows) != 1 || len(set.Columns) != 1 || set.Rows[0][0].Truncated {
			return nil, agentbridge.ErrProtocol
		}
		t.Definition = set.Rows[0][0].Text
	} else {
		if _, err := s.editScope(ctx, t); err != nil {
			return nil, err
		}
		params := map[string]string{"schema": o.Schema, "table": o.Name}
		seen := map[string]bool{}
		for _, c := range t.Columns {
			seen[c.Name] = true
		}
		if err := s.read(ctx, "get_table_ddl", params, &t.Definition); err != nil {
			return nil, err
		}
		var indexes []struct {
			Name    string
			Columns []string
			Unique  *bool `json:"is_unique"`
		}
		if err := s.read(ctx, "list_indexes", params, &indexes); err != nil {
			return nil, err
		}
		for _, index := range indexes {
			if index.Unique == nil || index.Name == "" {
				return nil, agentbridge.ErrProtocol
			}
			idx := contract.StructureIndex{Name: index.Name, Unique: *index.Unique}
			for i, name := range index.Columns {
				if !seen[name] {
					return nil, contract.ErrUnsupported
				}
				idx.Columns = append(idx.Columns, contract.StructureIndexColumn{Name: name, Position: int64(i + 1)})
			}
			t.Indexes = append(t.Indexes, idx)
		}
	}
	return t, nil
}

var _ contract.MetadataProvider = (*Session)(nil)

func literal(v string) string { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }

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
	q, err := agentbridge.DecodeQuery(r, decodeValue)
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
	set, err := s.dataQuery(ctx, "SELECT TABLE_TYPE,TABLE_NAME,TABLE_SCHEMA FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA="+literal(schema)+" AND TABLE_NAME="+literal(name), 1)
	if err != nil {
		return o, err
	}
	if len(set.Rows) != 1 || len(set.Columns) != 3 || set.Rows[0][1].Text != name || set.Rows[0][2].Text != schema {
		return o, connections.ErrNotFound
	}
	switch set.Rows[0][0].Text {
	case "BASE TABLE":
	case "VIEW":
		o.Kind = "view"
	default:
		return o, contract.ErrUnsupported
	}
	if original != (contract.ObjectRef{}) && original != o {
		return o, connections.ErrInvalid
	}
	return o, nil
}
