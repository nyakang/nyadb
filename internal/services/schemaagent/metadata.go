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
	if s.desc.Kind == connections.GBase8a {
		return s.gbaseDatabases(ctx)
	}
	var names []string
	params := map[string]bool{}
	// Vastbase B mode parses the DBX agent's ESCAPE clause as an
	// unterminated string. Read the unfiltered list and filter locally.
	mysqlMode := s.desc.Kind == connections.Vastbase && s.mode == "B"
	if mysqlMode {
		params["show_system_schemas"] = true
	}
	if err := s.read(ctx, "list_schemas", params, &names); err != nil {
		return nil, err
	}
	if s.desc.Kind == connections.UXDB {
		// The DBX agent deliberately omits ux_catalog from list_schemas.
		// Offer it for inspection only when this login can see the namespace.
		set, err := s.dataQuery(ctx, "SELECT nspname::text FROM ux_catalog.ux_namespace WHERE nspname='ux_catalog' AND ux_catalog.has_schema_privilege(oid,'USAGE')", 1)
		if err != nil {
			return nil, err
		}
		if len(set.Columns) != 1 {
			return nil, agentbridge.ErrProtocol
		}
		if len(set.Rows) == 1 && set.Rows[0][0].Text == "ux_catalog" {
			names = append(names, "ux_catalog")
		}
	}
	out := make([]contract.Namespace, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		if mysqlMode {
			upper := strings.ToUpper(name)
			if upper == "INFORMATION_SCHEMA" || strings.HasPrefix(upper, "SYS_") || strings.HasPrefix(upper, "XLOG_") {
				continue
			}
		}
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
	tables, err := s.relations(ctx, n)
	if err != nil {
		return nil, err
	}
	switch s.desc.Kind {
	case connections.HighGo, connections.Vastbase, connections.GBase8c:
	default:
		return tables, nil
	}
	programs, err := s.pgRoutines(ctx, n)
	if err != nil {
		return nil, err
	}
	sequences, err := s.pgSequences(ctx, n)
	if err != nil {
		return nil, err
	}
	return append(append(tables, programs...), sequences...), nil
}

// Keep table reads and writer preflight independent of routine lookups.
func (s *Session) relations(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	schema := s.qualifier(n)
	if n != s.Namespace(schema) || !sqltext.ValidName(schema) {
		return nil, connections.ErrInvalid
	}
	if s.desc.Kind == connections.GBase8s {
		return s.gbase8sBrowse(ctx, n)
	}
	var items []struct {
		Name, Schema, Comment string
		Type                  string `json:"object_type"`
		TableType             string `json:"table_type"`
	}
	method := "list_objects"
	if s.desc.Kind == connections.HighGo || s.desc.Kind == connections.GBase8c {
		method = "list_tables"
	} else if s.desc.Kind == connections.UXDB {
		// The routine lookup in list_objects references a column missing in 2.1.
		method = "list_tables"
	} else if s.desc.Kind == connections.Vastbase {
		// The package lookup in list_objects requires gs_namespace, which
		// is absent in G100 A mode. list_tables scopes relations by schema.
		method = "list_tables"
	}
	if err := s.read(ctx, method, map[string]string{"schema": schema}, &items); err != nil {
		return nil, err
	}
	out := make([]contract.DBObject, 0, len(items))
	seen := map[contract.ObjectRef]bool{}
	for _, item := range items {
		if method == "list_tables" {
			item.Schema, item.Type = schema, item.TableType
		}
		if item.Schema != schema || !sqltext.ValidName(item.Name) {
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
	ref, err := s.dataObject(ctx, o.ProfileID, s.qualifier(o.Namespace()), o.Name, o)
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
	if s.desc.Kind == connections.HighGo || s.desc.Kind == connections.GBase8c {
		if err := s.pgTriggers(ctx, t); err != nil {
			return nil, err
		}
	}
	return t, nil
}

func (s *Session) dataObject(ctx context.Context, id int64, schema, name string, want contract.ObjectRef) (contract.ObjectRef, error) {
	n := s.Namespace(schema)
	if id != s.id || !sqltext.ValidName(name) || want != (contract.ObjectRef{}) && (want.Namespace() != n || want.Name != name) {
		return want, connections.ErrInvalid
	}
	objects, err := s.relations(ctx, n)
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
	if s.desc.Kind == connections.Xugu || s.desc.Kind == connections.Oscar || s.desc.Kind == connections.Vastbase || s.desc.Kind == connections.GBase8a || s.desc.Kind == connections.GBase8s || s.desc.Kind == connections.UXDB {
		var source struct{ Name, Schema, Source string }
		if err := s.read(ctx, "get_object_source", map[string]string{"schema": s.qualifier(o.Namespace()), "name": o.Name, "object_type": "VIEW"}, &source); err != nil {
			return "", err
		}
		if source.Name != o.Name || source.Schema != s.qualifier(o.Namespace()) || source.Source == "" {
			return "", agentbridge.ErrProtocol
		}
		return source.Source, nil
	}
	sql := "SELECT TEXT FROM ALL_VIEWS WHERE OWNER=" + literal(o.Schema) + " AND VIEW_NAME=" + literal(o.Name)
	if s.desc.Kind == connections.Cache {
		sql = "SELECT VIEW_DEFINITION FROM INFORMATION_SCHEMA.VIEWS WHERE TABLE_SCHEMA=" + literal(o.Schema) + " AND TABLE_NAME=" + literal(o.Name)
	}
	if s.desc.Kind == connections.Vertica {
		sql = "SELECT view_definition FROM v_catalog.views WHERE table_schema=" + literal(o.Schema) + " AND table_name=" + literal(o.Name)
	}
	if s.desc.Kind == connections.GBase8c || s.desc.Kind == connections.HighGo {
		sql = "SELECT pg_catalog.pg_get_viewdef(c.oid,true) FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind='v' AND n.nspname=" + pgText(o.Schema) + " AND c.relname=" + pgText(o.Name)
	}
	set, err := s.dataQuery(ctx, sql, 1)
	if err != nil {
		return "", err
	}
	if len(set.Columns) != 1 || len(set.Rows) != 1 || set.Rows[0][0].Kind != contract.Text || set.Rows[0][0].Truncated {
		return "", agentbridge.ErrProtocol
	}
	return set.Rows[0][0].Text, nil
}

func (s *Session) tableParams(o contract.ObjectRef) map[string]string {
	schema, table := s.qualifier(o.Namespace()), o.Name
	if s.desc.Kind == connections.Oscar {
		schema, table = oscarPattern.Replace(schema), oscarPattern.Replace(table)
	}
	return map[string]string{"schema": schema, "table": table}
}

func (s *Session) columns(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	params := s.tableParams(o)
	var columns []struct {
		Name, Comment, Extra string
		ResolvedSchema       string  `json:"resolved_schema"`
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
	t := &contract.TableStructure{Object: o, Database: s.qualifier(o.Namespace()), Name: o.Name, Engine: s.desc.Label, Kind: "表"}
	seen := map[string]bool{}
	for i, c := range columns {
		if s.desc.Kind == connections.Vastbase && c.ResolvedSchema != "" && c.ResolvedSchema != o.Schema {
			return nil, agentbridge.ErrProtocol
		}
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
	if s.desc.Kind == connections.GBase8a {
		if err := s.gbaseColumns(ctx, t); err != nil {
			return nil, err
		}
	}
	if s.desc.Kind == connections.Vertica {
		return t, s.verticaColumns(ctx, t)
	} else if s.desc.Kind == connections.Cache {
		return t, s.cacheColumns(ctx, t)
	} else if s.desc.Kind == connections.GBase8s {
		return t, s.gbase8sColumns(ctx, t)
	}
	if s.mode != "" {
		// GBase 8c B mode reports a nullable PK through JDBC even though
		// pg_attribute has attnotnull. Recheck the exact table and column
		// order, since JDBC uses patterns and Vastbase B omits resolved_schema.
		sql := `SELECT a.attname::text, CASE WHEN a.attnotnull THEN 1 ELSE 0 END, a.atttypid::int, a.atttypmod
 FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid=a.attrelid
 JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE a.attnum>0 AND NOT a.attisdropped AND n.nspname=` + pgText(o.Schema) + " AND c.relname=" + pgText(o.Name) + " ORDER BY a.attnum"
		set, err := s.dataQuery(ctx, sql, len(columns))
		if err != nil {
			return nil, err
		}
		if len(set.Columns) != 4 || len(set.Rows) != len(columns) {
			return nil, agentbridge.ErrProtocol
		}
		for i, r := range set.Rows {
			if !s.pgColumnMatches(r[0].Text, columns[i].Name) || r[2].Kind != contract.Integer || r[3].Kind != contract.Integer || r[1].Kind != contract.Integer || r[1].Text != "0" && r[1].Text != "1" {
				return nil, agentbridge.ErrProtocol
			}
			t.Columns[i].Nullable = r[1].Text == "0"
			pgColumn(&t.Columns[i], r[2].Text, r[3].Text)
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
	if s.desc.Kind == connections.Vertica {
		return s.verticaDefinition(ctx, t)
	}
	params := s.tableParams(o)
	if s.desc.Kind != connections.GBase8c && s.desc.Kind != connections.HighGo {
		if err := s.read(ctx, "get_table_ddl", params, &t.Definition); err != nil {
			return err
		}
	}
	if s.desc.Kind == connections.Oscar {
		// DBX builds display DDL with the JDBC search patterns as identifiers.
		pattern := quote(params["schema"]) + "." + quote(params["table"])
		target := quote(o.Schema) + "." + quote(o.Name)
		t.Definition = strings.ReplaceAll(t.Definition, pattern, target)
	}
	if s.desc.Kind == connections.GBase8c || s.desc.Kind == connections.HighGo || s.desc.Kind == connections.Vastbase {
		if err := s.pgIndexes(ctx, t); err != nil {
			return err
		}
		if err := s.pgForeignKeys(ctx, t); err != nil {
			return err
		}
		if s.desc.Kind == connections.GBase8c {
			return s.gbase8cDefinition(ctx, t)
		}
		if s.desc.Kind == connections.HighGo {
			return s.highGoDefinition(ctx, t)
		}
		return nil
	}
	seen := map[string]bool{}
	for _, c := range t.Columns {
		seen[c.Name] = true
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
			// Some UXDB system tables have an implicit oid index.
			if !seen[name] && !(s.desc.Kind == connections.UXDB && o.Schema == "ux_catalog" && name == "oid") {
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
