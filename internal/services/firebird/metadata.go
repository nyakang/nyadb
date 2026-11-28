package firebird

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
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
		out, err = s.structure(child, original, o)
		return err
	})
	return
}

var _ contract.MetadataProvider = (*Session)(nil)
