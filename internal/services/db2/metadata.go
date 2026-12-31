package db2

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
		Name, Comment string
		Type          string `json:"table_type"`
	}
	if err := s.read(ctx, "list_tables", map[string]string{"schema": n.Schema}, &items); err != nil {
		return nil, err
	}
	out := make([]contract.DBObject, 0, len(items))
	seen := map[contract.ObjectRef]bool{}
	for _, item := range items {
		if !sqltext.ValidName(item.Name) {
			return nil, agentbridge.ErrProtocol
		}
		var label string
		switch item.Type {
		case "TABLE":
			label = "表"
		case "VIEW":
			label = "视图"
		default:
			return nil, contract.ErrUnsupported
		}
		ref := n.Object(strings.ToLower(item.Type), item.Name)
		if seen[ref] {
			return nil, agentbridge.ErrProtocol
		}
		seen[ref] = true
		out = append(out, contract.DBObject{Ref: ref, Name: item.Name, Kind: label, Engine: "Db2", Comment: item.Comment})
	}
	// DBX get_object_source returns the first routine under a name, regardless
	// of kind or overload. SPECIFICNAME identifies each standalone routine
	// even when another overload is added or dropped.
	sql := `SELECT ROUTINETYPE, ROUTINENAME, SPECIFICNAME, TEXT
 FROM SYSCAT.ROUTINES
 WHERE ROUTINEMODULENAME IS NULL AND ROUTINETYPE IN ('P','F')
 AND ROUTINESCHEMA=` + literal(n.Schema) + " ORDER BY ROUTINETYPE,ROUTINENAME,SPECIFICNAME"
	set, err := s.dataQuery(ctx, sql, 10000)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 4 {
		return nil, agentbridge.ErrProtocol
	}
	for _, r := range set.Rows {
		for _, v := range r[:3] {
			if v.Kind != contract.Text || v.Truncated || !sqltext.ValidName(v.Text) {
				return nil, agentbridge.ErrProtocol
			}
		}
		if r[3].Truncated || r[3].Kind != contract.Text && r[3].Kind != contract.Null {
			return nil, agentbridge.ErrProtocol
		}
		kind, label := "procedure", "存储过程"
		if r[0].Text == "F" {
			kind, label = "function", "函数"
		} else if r[0].Text != "P" {
			return nil, agentbridge.ErrProtocol
		}
		name := ident(r[1].Text) + " SPECIFIC " + ident(r[2].Text)
		ref := n.Object(kind, name)
		if seen[ref] {
			return nil, agentbridge.ErrProtocol
		}
		seen[ref] = true
		out = append(out, contract.DBObject{Ref: ref, Name: name, Kind: label, Engine: "Db2", Definition: r[3].Text})
	}
	sequences, err := s.sequences(ctx, n)
	if err != nil {
		return nil, err
	}
	return append(out, sequences...), nil
}

func (s *Session) source(ctx context.Context, o contract.ObjectRef) (string, error) {
	var source struct {
		Name, Schema, Source string
		Type                 string `json:"object_type"`
	}
	kind := strings.ToUpper(o.Kind)
	if err := s.read(ctx, "get_object_source", map[string]string{"schema": o.Schema, "name": o.Name, "object_type": kind}, &source); err != nil {
		return "", err
	}
	if source.Name != o.Name || source.Schema != o.Schema || source.Type != kind {
		return "", agentbridge.ErrProtocol
	}
	return source.Source, nil
}

func (s *Session) tableColumns(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if o.Namespace() != s.Namespace(o.Schema) || !sqltext.ValidName(o.Schema) || !sqltext.ValidName(o.Name) {
		return nil, connections.ErrInvalid
	}
	if o.Kind != "table" && o.Kind != "view" {
		return nil, contract.ErrUnsupported
	}
	params := map[string]string{"schema": o.Schema, "table": o.Name}
	var columns []struct {
		Name, Comment string
		Type          string  `json:"data_type"`
		Default       *string `json:"column_default"`
		Nullable      *bool   `json:"is_nullable"`
		Primary       *bool   `json:"is_primary_key"`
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
	t := &contract.TableStructure{Object: o, Database: o.Schema, Name: o.Name, Engine: "Db2", Kind: "表"}
	seen := map[string]bool{}
	for i, c := range columns {
		if !sqltext.ValidName(c.Name) || seen[c.Name] || c.Nullable == nil || c.Primary == nil || c.Type == "" {
			return nil, agentbridge.ErrProtocol
		}
		seen[c.Name] = true
		col := contract.StructureColumn{Name: c.Name, Position: int64(i + 1), Type: c.Type, DataType: c.Type, Nullable: *c.Nullable, Default: c.Default, Comment: c.Comment, NumericPrecision: c.Precision, NumericScale: c.Scale, CharacterMaxLength: c.Length}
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

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	t, err := s.tableColumns(ctx, o)
	if err != nil {
		return nil, err
	}
	if o.Kind == "view" {
		definition, err := s.source(ctx, o)
		if err != nil {
			return nil, err
		}
		t.Definition = definition
	} else {
		params := map[string]string{"schema": o.Schema, "table": o.Name}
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
		seen := make(map[string]bool, len(t.Columns))
		for _, col := range t.Columns {
			seen[col.Name] = true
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
		t.ForeignKeys, err = s.foreignKeys(ctx, o, seen)
		if err != nil {
			return nil, err
		}
	}
	// INSTEAD OF triggers belong to views, so read both kinds of target.
	set, err := s.dataQuery(ctx, `SELECT TRIGSCHEMA,TRIGNAME,TEXT FROM SYSCAT.TRIGGERS
 WHERE TABSCHEMA=`+literal(o.Schema)+" AND TABNAME="+literal(o.Name)+" ORDER BY TRIGSCHEMA,TRIGNAME", 10000)
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 3 {
		return nil, agentbridge.ErrProtocol
	}
	for _, r := range set.Rows {
		if r[0].Kind != contract.Text || r[1].Kind != contract.Text || !sqltext.ValidName(r[0].Text) || !sqltext.ValidName(r[1].Text) ||
			r[0].Truncated || r[1].Truncated || r[2].Truncated || (r[2].Kind != contract.Text && r[2].Kind != contract.Null) {
			return nil, agentbridge.ErrProtocol
		}
		t.Definitions = append(t.Definitions, contract.Definition{Kind: "trigger", Name: ident(r[0].Text) + "." + ident(r[1].Text), SQL: r[2].Text})
	}
	return t, nil
}

var _ contract.MetadataProvider = (*Session)(nil)
