package firebird

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

type catalogRow map[string]contract.Cell

func (r catalogRow) text(key string) string { return r[key].Text }
func (r catalogRow) optional(key string) *string {
	c, ok := r[key]
	if !ok || c.Kind == contract.Null {
		return nil
	}
	v := c.Text
	return &v
}
func (r catalogRow) number(key string) (int64, error) {
	c, ok := r[key]
	if !ok || c.Kind != contract.Integer {
		return 0, contract.ErrUnsupported
	}
	return strconv.ParseInt(c.Text, 10, 64)
}
func (s *Session) catalogRows(ctx context.Context, original *ManagedSession, sql string) ([]catalogRow, error) {
	r, err := original.Call(ctx, "execute_query", map[string]any{"sql": sql, "maxRows": 10000})
	s.observed("structure-catalog", r)
	if err != nil {
		return nil, err
	}
	if len(r.Result) > 8<<20 {
		return nil, contract.ErrUnsupported
	}
	q, err := agentbridge.DecodeQuery(r, DecodeValue)
	if err != nil {
		return nil, err
	}
	if q.SQL.Truncated || len(q.SQL.Sets) != 1 {
		return nil, contract.ErrUnsupported
	}
	set := q.SQL.Sets[0]
	var out []catalogRow
	for _, cells := range set.Rows {
		row := catalogRow{}
		for i, c := range set.Columns {
			if cells[i].Truncated {
				return nil, contract.ErrUnsupported
			}
			if _, exists := row[c.Name]; exists {
				return nil, contract.ErrUnsupported
			}
			row[c.Name] = cells[i].Clone()
		}
		out = append(out, row)
	}
	return out, nil
}

func fieldKind(typ string) contract.CellKind {
	switch strings.ToUpper(typ) {
	case "SMALLINT", "INTEGER", "BIGINT", "INT128":
		return contract.Integer
	case "NUMERIC", "DECIMAL", "DECFLOAT":
		return contract.Decimal
	case "FLOAT", "REAL", "DOUBLE PRECISION", "DOUBLE":
		return contract.Floating
	case "BOOLEAN":
		return contract.Boolean
	case "BINARY", "VARBINARY", "BLOB SUB_TYPE BINARY":
		return contract.Binary
	case "CHAR", "VARCHAR", "BLOB SUB_TYPE TEXT":
		return contract.Text
	case "DATE", "TIME", "TIMESTAMP", "TIME WITH TIME ZONE", "TIMESTAMP WITH TIME ZONE":
		return contract.DateTime
	default:
		return ""
	}
}

func (s *Session) structure(ctx context.Context, original *ManagedSession, o contract.ObjectRef) (*contract.TableStructure, error) {
	if original == nil || original.owner != s.process || !original.readSnapshot && !original.writeSnapshot || !sqltext.ValidName(o.Name) || o.Kind != "table" && o.Kind != "view" {
		return nil, connections.ErrInvalid
	}
	if err := s.check(o.Namespace()); err != nil {
		return nil, err
	}
	identity, err := s.catalogRows(ctx, original, `SELECT RDB$VIEW_BLR IS NOT NULL AS IS_VIEW,RDB$VIEW_SOURCE AS VIEW_SOURCE,RDB$SQL_SECURITY AS SQL_SECURITY,RDB$DESCRIPTION AS DESCRIPTION,RDB$RELATION_ID AS RELATION_ID,CAST(RDB$DB_KEY AS BLOB SUB_TYPE BINARY) AS DB_KEY,RDB$RECORD_VERSION AS "RECORD_VERSION",RDB$RELATION_TYPE AS RELATION_TYPE,RDB$EXTERNAL_FILE AS EXTERNAL_FILE FROM RDB$RELATIONS WHERE RDB$RELATION_NAME=`+sqltext.Literal(o.Name)+` AND COALESCE(RDB$SYSTEM_FLAG,0)=0`)
	if err != nil {
		return nil, err
	}
	if len(identity) != 1 || (identity[0].text("IS_VIEW") == "true") != (o.Kind == "view") {
		return nil, connections.ErrNotFound
	}
	t := &contract.TableStructure{Object: o, Database: o.Catalog, Name: o.Name, Kind: "表", Engine: "Firebird", Comment: identity[0].text("DESCRIPTION")}
	relation, e := identity[0].number("RELATION_ID")
	version, vErr := identity[0].number("RECORD_VERSION")
	key := identity[0]["DB_KEY"]
	if e != nil || vErr != nil || relation < 1 || version < 1 || key.Kind != contract.Binary || len(key.Bytes) != 8 {
		return nil, contract.ErrUnsupported
	}
	t.Incarnation = fmt.Sprintf("%d:%s:%d", relation, hex.EncodeToString(key.Bytes), version)
	if o.Kind == "view" {
		t.Kind = "视图"
		appendCatalogDefinition(t, o.Name, "VIEW QUERY", identity[0].optional("VIEW_SOURCE"))
		ddl, e := s.viewDeclaration(ctx, original, o.Name, identity[0].optional("VIEW_SOURCE"), identity[0].optional("SQL_SECURITY"))
		if e != nil {
			return nil, e
		}
		appendCatalogDefinition(t, o.Name, "VIEW DDL", &ddl)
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
	if err = s.native(ctx, original, "get_columns", map[string]string{"schema": "", "table": o.Name}, &columns); err != nil {
		return nil, err
	}
	fields, err := s.catalogRows(ctx, original, fieldCatalogSQL+sqltext.Literal(o.Name)+" ORDER BY RF.RDB$FIELD_POSITION")
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 || len(fields) != len(columns) || len(fields) > 4096 {
		return nil, contract.ErrUnsupported
	}
	known := map[string]bool{}
	domains := map[string]bool{}
	previousPosition := int64(-1)
	for i, c := range columns {
		f := fields[i]
		position, e := f.number("POSITION")
		if e != nil {
			return nil, e
		}
		if !sqltext.ValidName(c.Name) || known[c.Name] || c.Name != f.text("NAME") || position <= previousPosition || c.Nullable == nil || c.Primary == nil || c.Type == "" {
			return nil, contract.ErrUnsupported
		}
		// DROP COLUMN retains gaps in Firebird's native field positions.
		previousPosition = position
		known[c.Name] = true
		col := contract.StructureColumn{Name: c.Name, Type: c.Type, DataType: c.Type, ValueKind: fieldKind(c.Type), Position: position + 1, Nullable: *c.Nullable, Default: c.Default, Comment: f.text("DESCRIPTION"), NumericPrecision: c.Precision, NumericScale: c.Scale}
		if *c.Primary {
			col.Key = "PRI"
		}
		if c.Type == "DECFLOAT" {
			precision := int64(0)
			switch f.text("TYPE_CODE") {
			case "24":
				precision = 16
			case "25":
				precision = 34
			default:
				return nil, contract.ErrUnsupported
			}
			col.NumericPrecision = &precision
			col.Type = fmt.Sprintf("DECFLOAT(%d)", precision)
		}
		col.CharacterSet = f.optional("CHARSET")
		col.Collation = f.optional("COLLATION")
		switch code := f.text("TYPE_CODE"); code {
		case "14", "37":
			length, e := f.number("CHAR_LENGTH")
			if e != nil || length < 1 {
				return nil, contract.ErrUnsupported
			}
			col.CharacterMaxLength = &length
			if f.text("CHARSET") == "OCTETS" {
				col.DataType = "VARBINARY"
				if code == "14" {
					col.DataType = "BINARY"
				}
				col.ValueKind = contract.Binary
			}
			col.Type = fmt.Sprintf("%s(%d)", col.DataType, length)
		}
		if col.ValueKind == contract.Decimal && c.Precision != nil && c.Scale != nil && (c.Type == "DECIMAL" || c.Type == "NUMERIC") {
			col.Type = fmt.Sprintf("%s(%d,%d)", c.Type, *c.Precision, *c.Scale)
		}
		if dimensions := f.optional("DIMENSIONS"); dimensions != nil {
			col.DataType = "ARRAY"
			col.ValueKind = ""
			col.Type = c.Type + " ARRAY"
			col.Extra = "array dimensions=" + *dimensions + "; value reads unsupported by Jaybird"
		}
		if domain := f.text("DOMAIN_NAME"); !strings.HasPrefix(domain, "RDB$") {
			col.Extra = joinProperty(col.Extra, "domain "+quotedName(domain))
			if check := f.optional("DOMAIN_CHECK"); check != nil {
				col.Extra = joinProperty(col.Extra, *check)
			}
			if !domains[domain] {
				domains[domain] = true
				definitions, err := s.domainDefinitions(ctx, original, domain)
				if err != nil && !errors.Is(err, contract.ErrUnsupported) {
					return nil, err
				}
				t.Definitions = append(t.Definitions, definitions...)
				appendCatalogDefinition(t, domain, "DOMAIN DEFAULT", f.optional("DOMAIN_DEFAULT"))
				appendCatalogDefinition(t, domain, "DOMAIN CHECK", f.optional("DOMAIN_CHECK"))
			}
		}
		appendCatalogDefinition(t, col.Name, "DEFAULT", f.optional("COLUMN_DEFAULT"))
		if computed := f.optional("COMPUTED"); computed != nil {
			col.Generated = true
			col.Generation = contract.GenerationComputed
			col.Extra = joinProperty(col.Extra, "COMPUTED BY "+*computed)
			appendCatalogDefinition(t, col.Name, "COMPUTED", computed)
		}
		if identity := f.optional("IDENTITY_KIND"); identity != nil {
			if col.Generated {
				return nil, contract.ErrUnsupported
			}
			col.Generated = true
			col.Generation = contract.GenerationIdentityAlways
			kind := "ALWAYS"
			if *identity == "1" {
				kind = "BY DEFAULT"
				col.Generation = contract.GenerationIdentityDefault
			} else if *identity != "0" {
				return nil, contract.ErrUnsupported
			}
			start, e := f.number("IDENTITY_START")
			increment, incrementErr := f.number("IDENTITY_INCREMENT")
			if e != nil || incrementErr != nil || increment == 0 {
				return nil, contract.ErrUnsupported
			}
			identitySource := fmt.Sprintf("GENERATED %s AS IDENTITY (START WITH %d INCREMENT BY %d)", kind, start, increment)
			col.Extra = joinProperty(col.Extra, identitySource)
			appendCatalogDefinition(t, col.Name, "IDENTITY", &identitySource)
		}
		t.Columns = append(t.Columns, col)
	}
	if o.Kind == "table" {
		if err = s.structureIndexes(ctx, original, t, known); err != nil {
			return nil, err
		}
		if err = s.structureForeignKeys(ctx, original, t, known); err != nil {
			return nil, err
		}
		if err = s.structureChecks(ctx, original, t); err != nil {
			return nil, err
		}
		ddl, e := s.tableDeclaration(ctx, original, t, identity[0])
		if e == nil {
			appendCatalogDefinition(t, o.Name, "TABLE DDL", &ddl)
		} else if !errors.Is(e, contract.ErrUnsupported) {
			return nil, e
		}
	}
	if comment := identity[0].optional("DESCRIPTION"); comment != nil {
		kind := strings.ToUpper(o.Kind)
		ddl := "COMMENT ON " + kind + " " + quotedName(o.Name) + " IS " + sqltext.Literal(*comment)
		appendCatalogDefinition(t, o.Name, kind+" COMMENT DDL", &ddl)
	}
	for _, field := range fields {
		if comment := field.optional("DESCRIPTION"); comment != nil {
			ddl := "COMMENT ON COLUMN " + quotedName(o.Name) + "." + quotedName(field.text("NAME")) + " IS " + sqltext.Literal(*comment)
			appendCatalogDefinition(t, field.text("NAME"), "COLUMN COMMENT DDL", &ddl)
		}
	}
	t.Editable = o.Kind == "table" && identity[0].text("RELATION_TYPE") == "0" && len(dataKeys(t)) > 0 && s.config.Charset == "UTF8" && s.config.DataCharset == "" && s.config.SQLDialect == 3
	for _, c := range t.Columns {
		if c.ValueKind == "" {
			t.Editable = false
		}
	}
	return t, nil
}
func quotedName(name string) string { return "\"" + strings.ReplaceAll(name, "\"", "\"\"") + "\"" }
func joinProperty(left, right string) string {
	if left == "" {
		return right
	}
	return left + "; " + right
}

const fieldCatalogSQL = `SELECT TRIM(TRAILING FROM RF.RDB$FIELD_NAME) AS "NAME",RF.RDB$FIELD_POSITION AS "POSITION",RF.RDB$DESCRIPTION AS "DESCRIPTION",
TRIM(TRAILING FROM RF.RDB$FIELD_SOURCE) AS "DOMAIN_NAME",F.RDB$FIELD_TYPE AS "TYPE_CODE",F.RDB$DIMENSIONS AS "DIMENSIONS",
F.RDB$CHARACTER_LENGTH AS "CHAR_LENGTH",F.RDB$VALIDATION_SOURCE AS "DOMAIN_CHECK",F.RDB$COMPUTED_SOURCE AS "COMPUTED",
F.RDB$DEFAULT_SOURCE AS "DOMAIN_DEFAULT",RF.RDB$DEFAULT_SOURCE AS "COLUMN_DEFAULT",
G.RDB$INITIAL_VALUE AS "IDENTITY_START",G.RDB$GENERATOR_INCREMENT AS "IDENTITY_INCREMENT",
RF.RDB$IDENTITY_TYPE AS "IDENTITY_KIND",TRIM(TRAILING FROM CS.RDB$CHARACTER_SET_NAME) AS "CHARSET",
TRIM(TRAILING FROM CO.RDB$COLLATION_NAME) AS "COLLATION"
FROM RDB$RELATION_FIELDS RF JOIN RDB$FIELDS F ON F.RDB$FIELD_NAME=RF.RDB$FIELD_SOURCE
LEFT JOIN RDB$GENERATORS G ON G.RDB$GENERATOR_NAME=RF.RDB$GENERATOR_NAME
LEFT JOIN RDB$CHARACTER_SETS CS ON CS.RDB$CHARACTER_SET_ID=F.RDB$CHARACTER_SET_ID
LEFT JOIN RDB$COLLATIONS CO ON CO.RDB$CHARACTER_SET_ID=F.RDB$CHARACTER_SET_ID AND CO.RDB$COLLATION_ID=COALESCE(RF.RDB$COLLATION_ID,F.RDB$COLLATION_ID)
WHERE RF.RDB$RELATION_NAME=`

func (s *Session) structureIndexes(ctx context.Context, original *ManagedSession, t *contract.TableStructure, known map[string]bool) error {
	rows, err := s.catalogRows(ctx, original, indexCatalogSQL+sqltext.Literal(t.Name)+" ORDER BY I.RDB$INDEX_NAME,SG.RDB$FIELD_POSITION")
	if err != nil {
		return err
	}
	byName := map[string]int{}
	declarationRows := map[string][]catalogRow{}
	for _, row := range rows {
		name := row.text("NAME")
		if !sqltext.ValidName(name) {
			return contract.ErrUnsupported
		}
		declarationRows[name] = append(declarationRows[name], row)
		at, exists := byName[name]
		if !exists {
			kind := "INDEX"
			unique := row.text("IS_UNIQUE") == "1"
			if row.text("CONSTRAINT_TYPE") == "PRIMARY KEY" {
				kind = "PRIMARY KEY"
			} else if unique {
				kind = "UNIQUE"
			}
			if row.optional("EXPRESSION") != nil {
				kind += " EXPRESSION"
			}
			if row.optional("CONDITION") != nil {
				kind += " PARTIAL"
			}
			if row.text("INACTIVE") == "1" {
				kind += " INACTIVE"
			}
			at = len(t.Indexes)
			byName[name] = at
			t.Indexes = append(t.Indexes, contract.StructureIndex{Name: name, Type: kind, Unique: unique})
			if expression := row.optional("EXPRESSION"); expression != nil {
				t.Definitions = append(t.Definitions, contract.Definition{Name: name, Kind: "index expression", SQL: *expression})
			}
			if condition := row.optional("CONDITION"); condition != nil {
				t.Definitions = append(t.Definitions, contract.Definition{Name: name, Kind: "index predicate", SQL: *condition})
			}
		}
		if column := row.optional("COLUMN_NAME"); column != nil {
			position, e := row.number("POSITION")
			if e != nil || !known[*column] || position != int64(len(t.Indexes[at].Columns)) {
				return contract.ErrUnsupported
			}
			direction := "ASC"
			if row.text("DESCENDING") == "1" {
				direction = "DESC"
			}
			t.Indexes[at].Columns = append(t.Indexes[at].Columns, contract.StructureIndexColumn{Name: *column, Position: position + 1, Direction: direction})
		} else if row.optional("EXPRESSION") == nil {
			return contract.ErrUnsupported
		}
	}
	for _, index := range t.Indexes {
		parts := declarationRows[index.Name]
		ddl, err := indexDeclaration(t.Name, parts)
		if err != nil && !errors.Is(err, contract.ErrUnsupported) {
			return err
		}
		if err == nil {
			appendCatalogDefinition(t, index.Name, "INDEX DDL", &ddl)
		}
		if comment := parts[0].optional("DESCRIPTION"); comment != nil {
			ddl := "COMMENT ON INDEX " + quotedName(index.Name) + " IS " + sqltext.Literal(*comment)
			appendCatalogDefinition(t, index.Name, "INDEX COMMENT DDL", &ddl)
		}
	}
	return nil
}

const indexCatalogSQL = `SELECT TRIM(TRAILING FROM I.RDB$INDEX_NAME) AS "NAME",I.RDB$UNIQUE_FLAG AS "IS_UNIQUE",
I.RDB$INDEX_TYPE AS "DESCENDING",I.RDB$INDEX_INACTIVE AS "INACTIVE",I.RDB$SEGMENT_COUNT AS "SEGMENTS",
I.RDB$EXPRESSION_SOURCE AS "EXPRESSION",I.RDB$CONDITION_SOURCE AS "CONDITION",I.RDB$DESCRIPTION AS "DESCRIPTION",
TRIM(TRAILING FROM SG.RDB$FIELD_NAME) AS "COLUMN_NAME",SG.RDB$FIELD_POSITION AS "POSITION",
TRIM(TRAILING FROM RC.RDB$CONSTRAINT_TYPE) AS "CONSTRAINT_TYPE"
FROM RDB$INDICES I LEFT JOIN RDB$INDEX_SEGMENTS SG ON SG.RDB$INDEX_NAME=I.RDB$INDEX_NAME
LEFT JOIN RDB$RELATION_CONSTRAINTS RC ON RC.RDB$INDEX_NAME=I.RDB$INDEX_NAME
WHERE I.RDB$RELATION_NAME=`

func (s *Session) structureForeignKeys(ctx context.Context, original *ManagedSession, t *contract.TableStructure, known map[string]bool) error {
	rows, err := s.catalogRows(ctx, original, foreignKeyCatalogSQL+sqltext.Literal(t.Name)+" ORDER BY RC.RDB$CONSTRAINT_NAME,SG.RDB$FIELD_POSITION")
	if err != nil {
		return err
	}
	byName := map[string]int{}
	for _, row := range rows {
		name, column, targetColumn, targetTable := row.text("NAME"), row.text("COLUMN_NAME"), row.text("TARGET_COLUMN"), row.text("TARGET_TABLE")
		if !sqltext.ValidName(name) || !known[column] || !sqltext.ValidName(targetColumn) || !sqltext.ValidName(targetTable) {
			return contract.ErrUnsupported
		}
		at, exists := byName[name]
		if !exists {
			at = len(t.ForeignKeys)
			byName[name] = at
			t.ForeignKeys = append(t.ForeignKeys, contract.StructureForeignKey{Name: name, ReferencedDatabase: t.Database, ReferencedTable: targetTable, OnUpdate: row.text("ON_UPDATE"), OnDelete: row.text("ON_DELETE")})
		}
		position, e := row.number("POSITION")
		if e != nil || position != int64(len(t.ForeignKeys[at].Columns)) {
			return contract.ErrUnsupported
		}
		t.ForeignKeys[at].Columns = append(t.ForeignKeys[at].Columns, contract.StructureForeignKeyColumn{Name: column, ReferencedName: targetColumn, Position: position + 1})
	}
	return nil
}

const foreignKeyCatalogSQL = `SELECT TRIM(TRAILING FROM RC.RDB$CONSTRAINT_NAME) AS "NAME",
TRIM(TRAILING FROM SG.RDB$FIELD_NAME) AS "COLUMN_NAME",SG.RDB$FIELD_POSITION AS "POSITION",
TRIM(TRAILING FROM TARGET.RDB$RELATION_NAME) AS "TARGET_TABLE",TRIM(TRAILING FROM TSG.RDB$FIELD_NAME) AS "TARGET_COLUMN",
TRIM(REF.RDB$UPDATE_RULE) AS "ON_UPDATE",TRIM(REF.RDB$DELETE_RULE) AS "ON_DELETE"
FROM RDB$RELATION_CONSTRAINTS RC JOIN RDB$REF_CONSTRAINTS REF ON REF.RDB$CONSTRAINT_NAME=RC.RDB$CONSTRAINT_NAME
JOIN RDB$RELATION_CONSTRAINTS TARGET ON TARGET.RDB$CONSTRAINT_NAME=REF.RDB$CONST_NAME_UQ
JOIN RDB$INDEX_SEGMENTS SG ON SG.RDB$INDEX_NAME=RC.RDB$INDEX_NAME
JOIN RDB$INDEX_SEGMENTS TSG ON TSG.RDB$INDEX_NAME=TARGET.RDB$INDEX_NAME AND TSG.RDB$FIELD_POSITION=SG.RDB$FIELD_POSITION
WHERE RC.RDB$CONSTRAINT_TYPE='FOREIGN KEY' AND RC.RDB$RELATION_NAME=`
