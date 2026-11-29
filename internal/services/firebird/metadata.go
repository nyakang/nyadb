package firebird

import (
	"context"
	"encoding/json"
	"sort"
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
		out, err = s.browse(child, original, n)
		return err
	})
	return
}

func (s *Session) browse(ctx context.Context, original *ManagedSession, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if original == nil || original.owner != s.process || !original.readSnapshot {
		return nil, connections.ErrInvalid
	}
	if err := s.check(n); err != nil {
		return nil, err
	}
	out, err := s.sequences(ctx, original, n)
	if err != nil {
		return nil, err
	}
	var objects []struct {
		Name, Schema, Comment string
		Type                  string `json:"object_type"`
		Parent                string `json:"parent_name"`
	}
	if err = s.native(ctx, original, "list_objects", map[string]string{"schema": ""}, &objects); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, o := range objects {
		// The reference listing trims generator names. Native catalog rows
		// above are authoritative, including names differing by leading space.
		if o.Type == "SEQUENCE" {
			continue
		}
		if o.Schema != "" || !sqltext.ValidName(o.Name) {
			return nil, contract.ErrUnsupported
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
		case "TRIGGER":
			kind, label = "trigger", "触发器"
		case "PACKAGE", "PACKAGE_BODY":
			kind, label = strings.ToLower(o.Type), "包"
		case "INDEX":
			kind, label = "index", "索引"
		default:
			return nil, contract.ErrUnsupported
		}
		key := kind + "\x00" + o.Name
		if seen[key] {
			return nil, contract.ErrUnsupported
		}
		seen[key] = true
		object := contract.DBObject{Ref: n.Object(kind, o.Name), Name: o.Name, Kind: label, Engine: "Firebird", Comment: o.Comment}
		if o.Parent != "" {
			object.ParentObject = n.Object("table", o.Parent)
		}
		out = append(out, object)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Ref.Kind < out[j].Ref.Kind
	})
	return out, nil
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
