package firebird

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) check(n contract.NamespaceRef) error {
	if n != s.Namespace("") {
		return connections.ErrInvalid
	}
	if !s.Alive() {
		return contract.ErrRevoked
	}
	return nil
}
func (s *Session) native(ctx context.Context, original *ManagedSession, method string, params any, out any) error {
	r, err := original.Call(ctx, method, params)
	s.observed(method, r)
	if err != nil {
		return err
	}
	if !r.ExecutorAcknowledged || len(r.Result) > 8<<20 || string(r.Result) == "null" || json.Unmarshal(r.Result, out) != nil {
		return contract.ErrUnsupported
	}
	return nil
}
func (s *Session) Namespaces(ctx context.Context) (out []contract.Namespace, err error) {
	err = s.withMetadata(ctx, func(child context.Context, original *ManagedSession) error {
		var databases []struct {
			Name string `json:"name"`
		}
		if e := s.native(child, original, "list_databases", nil, &databases); e != nil {
			return e
		}
		if len(databases) != 1 || databases[0].Name != s.config.Database {
			return contract.ErrUnsupported
		}
		out = []contract.Namespace{{Ref: s.Namespace(""), Label: s.config.Database}}
		return nil
	})
	return
}
func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) (out []contract.DBObject, err error) {
	if err = s.check(n); err != nil {
		return
	}
	err = s.withMetadata(ctx, func(child context.Context, original *ManagedSession) error {
		var objects []struct {
			Name, Schema, Comment string
			Type                  string `json:"object_type"`
			Parent                string `json:"parent_name"`
		}
		if e := s.native(child, original, "list_objects", map[string]string{"schema": ""}, &objects); e != nil {
			return e
		}
		seen := map[string]bool{}
		for _, o := range objects {
			if o.Schema != "" || !sqltext.ValidName(o.Name) {
				return contract.ErrUnsupported
			}
			kind, label := "", ""
			switch o.Type {
			case "TABLE":
				kind, label = "table", "表"
			case "VIEW":
				kind, label = "view", "视图"
			case "SYSTEM TABLE", "SYSTEM VIEW":
				continue
			case "FUNCTION", "FUNCTION_INTERNAL", "FUNCTION_EXTERNAL":
				kind, label = "function", "函数"
			case "PROCEDURE":
				kind, label = "procedure", "存储过程"
			case "SEQUENCE":
				kind, label = "sequence", "序列"
			case "TRIGGER":
				kind, label = "trigger", "触发器"
			case "PACKAGE", "PACKAGE_BODY":
				kind, label = strings.ToLower(o.Type), "包"
			case "INDEX":
				kind, label = "index", "索引"
			default:
				return contract.ErrUnsupported
			}
			key := kind + "\x00" + o.Name
			if seen[key] {
				return contract.ErrUnsupported
			}
			seen[key] = true
			object := contract.DBObject{Ref: n.Object(kind, o.Name), Name: o.Name, Kind: label, Engine: "Firebird", Comment: o.Comment}
			if o.Parent != "" {
				object.ParentObject = n.Object("table", o.Parent)
			}
			out = append(out, object)
		}
		return nil
	})
	return
}
func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (out *contract.TableStructure, err error) {
	if err = s.check(o.Namespace()); err != nil {
		return
	}
	if !sqltext.ValidName(o.Name) || o.Kind != "table" && o.Kind != "view" {
		return nil, connections.ErrInvalid
	}
	err = s.withMetadata(ctx, func(child context.Context, original *ManagedSession) error {
		// Verify exact case-sensitive identity before JDBC metadata, which can
		// otherwise apply wildcard/case fallback rules to similarly named tables.
		r, e := original.Call(child, "execute_query", map[string]any{"sql": "SELECT RDB$VIEW_BLR IS NOT NULL FROM RDB$RELATIONS WHERE RDB$RELATION_NAME = " + sqltext.Literal(o.Name), "maxRows": 2})
		s.observed("table-identity", r)
		if e != nil {
			return e
		}
		identity, e := agentbridge.DecodeQuery(r, DecodeValue)
		if e != nil {
			return e
		}
		if len(identity.SQL.Sets) != 1 || len(identity.SQL.Sets[0].Rows) != 1 || len(identity.SQL.Sets[0].Rows[0]) != 1 {
			return connections.ErrNotFound
		}
		if (identity.SQL.Sets[0].Rows[0][0].Text == "true") != (o.Kind == "view") {
			return connections.ErrNotFound
		}
		var columns []struct {
			Name      string  `json:"name"`
			Type      string  `json:"data_type"`
			Nullable  *bool   `json:"is_nullable"`
			Primary   *bool   `json:"is_primary_key"`
			Default   *string `json:"column_default"`
			Precision *int64  `json:"numeric_precision"`
			Scale     *int64  `json:"numeric_scale"`
			Length    *int64  `json:"character_maximum_length"`
			Comment   string
		}
		if e := s.native(child, original, "get_columns", map[string]string{"schema": "", "table": o.Name}, &columns); e != nil {
			return e
		}
		if len(columns) == 0 {
			return connections.ErrNotFound
		}
		if len(columns) > 4096 {
			return contract.ErrUnsupported
		}
		out = &contract.TableStructure{Object: o, Database: o.Catalog, Name: o.Name, Kind: "表", Engine: "Firebird"}
		if o.Kind == "view" {
			out.Kind = "视图"
		}
		seen := map[string]bool{}
		for i, c := range columns {
			if !sqltext.ValidName(c.Name) || c.Type == "" || c.Nullable == nil || c.Primary == nil || seen[c.Name] {
				return contract.ErrUnsupported
			}
			seen[c.Name] = true
			col := contract.StructureColumn{Name: c.Name, Type: c.Type, DataType: c.Type, Position: int64(i + 1), Nullable: *c.Nullable, Default: c.Default, NumericPrecision: c.Precision, NumericScale: c.Scale, CharacterMaxLength: c.Length, Comment: c.Comment}
			if *c.Primary {
				col.Key = "PRI"
			}
			out.Columns = append(out.Columns, col)
		}
		return nil
	})
	return
}

var _ contract.MetadataProvider = (*Session)(nil)
