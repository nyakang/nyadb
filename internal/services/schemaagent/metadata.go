package schemaagent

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
		// These DBX groups refer to database-wide objects, never SQL schemas.
		if s.desc.Kind == connections.Xugu && (name == "\x00DBX_XUGU_PUBLIC_SYNONYMS" || name == "\x00DBX_XUGU_SCHEDULER_JOBS") {
			continue
		}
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
	seen := map[contract.ObjectRef]bool{}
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
		default:
			// Only relations have a verified workbench action.
			continue
		}
		ref := n.Object(strings.ToLower(item.Type), item.Name)
		if seen[ref] {
			return nil, agentbridge.ErrProtocol
		}
		seen[ref] = true
		out = append(out, contract.DBObject{Ref: ref, Name: item.Name, Kind: label, Engine: s.desc.Label, Comment: item.Comment})
	}
	return out, nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	ref, err := s.dataObject(ctx, o.ProfileID, o.Schema, o.Name, o)
	if err != nil {
		return nil, err
	}
	t, err := s.columns(ctx, ref)
	if err != nil {
		return nil, err
	}
	if ref.Kind == "view" {
		t.Definition, err = s.viewSource(ctx, ref)
	} else {
		err = s.tableDetails(ctx, t)
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Session) dataObject(ctx context.Context, id int64, schema, name string, want contract.ObjectRef) (contract.ObjectRef, error) {
	n := s.Namespace(schema)
	if id != s.id || !sqltext.ValidName(name) || want != (contract.ObjectRef{}) && (want.Namespace() != n || want.Name != name) {
		return want, connections.ErrInvalid
	}
	objects, err := s.Browse(ctx, n)
	if err != nil {
		return want, err
	}
	for _, obj := range objects {
		if obj.Name != name {
			continue
		}
		if want != (contract.ObjectRef{}) && obj.Ref != want {
			return want, connections.ErrInvalid
		}
		return obj.Ref, nil
	}
	return want, connections.ErrNotFound
}

func (s *Session) viewSource(ctx context.Context, o contract.ObjectRef) (string, error) {
	if s.desc.Kind == connections.Xugu || s.desc.Kind == connections.Oscar {
		var source struct{ Name, Schema, Source string }
		if err := s.read(ctx, "get_object_source", map[string]string{"schema": o.Schema, "name": o.Name, "object_type": "VIEW"}, &source); err != nil {
			return "", err
		}
		if source.Name != o.Name || source.Schema != o.Schema || source.Source == "" {
			return "", agentbridge.ErrProtocol
		}
		return source.Source, nil
	}
	set, err := s.dataQuery(ctx, "SELECT TEXT FROM ALL_VIEWS WHERE OWNER="+literal(o.Schema)+" AND VIEW_NAME="+literal(o.Name), 1)
	if err != nil {
		return "", err
	}
	if len(set.Columns) != 1 || len(set.Rows) != 1 || set.Rows[0][0].Kind != contract.Text || set.Rows[0][0].Truncated {
		return "", agentbridge.ErrProtocol
	}
	return set.Rows[0][0].Text, nil
}

func (s *Session) tableParams(o contract.ObjectRef) map[string]string {
	schema, table := o.Schema, o.Name
	if s.desc.Kind == connections.Oscar {
		schema, table = oscarPattern.Replace(schema), oscarPattern.Replace(table)
	}
	return map[string]string{"schema": schema, "table": table}
}

func (s *Session) columns(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	params := s.tableParams(o)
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
	t := &contract.TableStructure{Object: o, Database: o.Schema, Name: o.Name, Engine: s.desc.Label, Kind: "表"}
	seen := map[string]bool{}
	for i, c := range columns {
		if !sqltext.ValidName(c.Name) || seen[c.Name] || c.Nullable == nil || c.Primary == nil || c.Type == "" {
			return nil, agentbridge.ErrProtocol
		}
		seen[c.Name] = true
		col := contract.StructureColumn{Name: c.Name, Position: int64(i + 1), Type: c.Type, DataType: c.Type, Nullable: *c.Nullable, Default: c.Default, Extra: c.Extra, Generated: strings.EqualFold(c.Extra, "identity") || strings.EqualFold(c.Extra, "auto_increment"), Comment: c.Comment, NumericPrecision: c.Precision, NumericScale: c.Scale, CharacterMaxLength: c.Length}
		if *c.Primary {
			col.Key = "PRI"
		}
		t.Columns = append(t.Columns, col)
	}
	if o.Kind == "view" {
		t.Kind = "视图"
	}
	if s.desc.Kind == connections.Oscar {
		if err := s.oscarColumns(ctx, t); err != nil {
			return nil, err
		}
	}
	if s.desc.Kind == connections.YashanDB {
		// JDBC getColumns treats '_' and '%' as wildcards. Check the exact
		// relation and order before associating any metadata with this object.
		set, err := s.dataQuery(ctx, "SELECT COLUMN_NAME,IDENTITY_COLUMN FROM ALL_TAB_COLUMNS WHERE OWNER="+literal(o.Schema)+" AND TABLE_NAME="+literal(o.Name)+" ORDER BY COLUMN_ID", len(columns))
		if err != nil {
			return nil, err
		}
		if len(set.Columns) != 2 || len(set.Rows) != len(columns) {
			return nil, agentbridge.ErrProtocol
		}
		for i, row := range set.Rows {
			if row[1].Text == "Y" {
				t.Columns[i].Generated = true
				t.Columns[i].Extra = "identity"
			}
			if row[0].Text != columns[i].Name {
				return nil, agentbridge.ErrProtocol
			}
		}
	}
	return t, nil
}

func (s *Session) tableDetails(ctx context.Context, t *contract.TableStructure) error {
	o := t.Object
	params := s.tableParams(o)
	seen := map[string]bool{}
	for _, c := range t.Columns {
		seen[c.Name] = true
	}
	if err := s.read(ctx, "get_table_ddl", params, &t.Definition); err != nil {
		return err
	}
	if s.desc.Kind == connections.Oscar {
		// DBX builds display DDL with the JDBC search patterns as identifiers.
		pattern := quote(params["schema"]) + "." + quote(params["table"])
		target := quote(o.Schema) + "." + quote(o.Name)
		t.Definition = strings.ReplaceAll(t.Definition, pattern, target)
	}
	var indexes []struct {
		Name    string
		Columns []string
		Unique  *bool `json:"is_unique"`
	}
	if err := s.read(ctx, "list_indexes", params, &indexes); err != nil {
		return err
	}
	for _, index := range indexes {
		if index.Unique == nil || index.Name == "" {
			return agentbridge.ErrProtocol
		}
		idx := contract.StructureIndex{Name: index.Name, Unique: *index.Unique}
		for i, name := range index.Columns {
			if !seen[name] {
				return contract.ErrUnsupported
			}
			idx.Columns = append(idx.Columns, contract.StructureIndexColumn{Name: name, Position: int64(i + 1)})
		}
		t.Indexes = append(t.Indexes, idx)
	}
	return nil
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
	q, err := agentbridge.DecodeQuery(r, s.decodeValue)
	if err != nil {
		return empty, err
	}
	if q.SQL.Truncated || len(q.SQL.Sets) != 1 || len(q.SQL.Sets[0].Rows) > limit {
		return empty, agentbridge.ErrProtocol
	}
	return q.SQL.Sets[0], nil
}
