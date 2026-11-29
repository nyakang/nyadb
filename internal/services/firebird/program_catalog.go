package firebird

import (
	"context"
	"errors"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
)

// Routine names are canonical SQL paths, as PostgreSQL routine names include
// their signatures. Always quote every component: a standalone "P.F" and a
// package member "P"."F" must remain distinct in name-keyed workbench APIs.
func routineName(name, owner string) (string, error) {
	if !sqltext.ValidName(name) || owner != "" && !sqltext.ValidName(owner) {
		return "", contract.ErrUnsupported
	}
	quoted, err := sqltext.Identifier(name, false)
	if err != nil || owner == "" {
		return quoted, err
	}
	parent, err := sqltext.Identifier(owner, false)
	return parent + "." + quoted, err
}

func nativeSQLSecurity(row catalogRow) (string, error) {
	value := row.optional("SQL_SECURITY")
	// NULL inherits policy; never invent one.
	if value == nil {
		return "", nil
	}
	switch *value {
	case "true":
		return "DEFINER", nil
	case "false":
		return "INVOKER", nil
	default:
		return "", contract.ErrUnsupported
	}
}

func (s *Session) catalogObjects(ctx context.Context, original *ManagedSession, n contract.NamespaceRef) ([]contract.DBObject, error) {
	var out []contract.DBObject
	newObject := func(row catalogRow, kind, label, name string) (contract.DBObject, error) {
		if !sqltext.ValidName(name) {
			return contract.DBObject{}, contract.ErrUnsupported
		}
		return contract.DBObject{Ref: n.Object(kind, name), Name: name, Kind: label, Engine: "Firebird", Comment: row.text("DESCRIPTION"), Definer: row.text("OWNER")}, nil
	}
	relations := map[string]contract.ObjectRef{}
	rows, err := s.catalogRows(ctx, original, relationObjectsSQL)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		kind, label := "table", "表"
		if row.text("IS_VIEW") == "true" {
			kind, label = "view", "视图"
		}
		object, e := newObject(row, kind, label, row.text("NAME"))
		if e != nil {
			return nil, e
		}
		if kind == "view" {
			object.Definition = row.text("SOURCE")
			object.ProgramSource = &contract.ProgramSource{Owner: object.Ref, Body: row.optional("SOURCE")}
			ddl, e := s.viewDeclaration(ctx, original, object.Name, row.optional("SOURCE"), row.optional("SQL_SECURITY"))
			if e == nil {
				object.ProgramSource.ReconstructedDDL = &ddl
			} else if !errors.Is(e, contract.ErrUnsupported) {
				return nil, e
			}
		}
		relations[object.Name] = object.Ref
		out = append(out, object)
	}
	packages := map[string]contract.DBObject{}
	rows, err = s.catalogRows(ctx, original, packageObjectsSQL)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		object, e := newObject(row, "package", "包", row.text("NAME"))
		if e != nil {
			return nil, e
		}
		object.SQLSecurity, e = nativeSQLSecurity(row)
		if e != nil {
			return nil, e
		}
		object.ProgramSource = &contract.ProgramSource{Owner: object.Ref, Header: row.optional("HEADER"), Body: row.optional("BODY")}
		ddl, e := packageDeclaration(object)
		if e == nil {
			object.ProgramSource.ReconstructedDDL = &ddl
		} else if !errors.Is(e, contract.ErrUnsupported) {
			return nil, e
		}
		object.Definition = sourceText(object.ProgramSource)
		packages[object.Name] = object
		out = append(out, object)
	}
	for _, routine := range []struct{ kind, label, sql string }{
		{"function", "函数", functionObjectsSQL}, {"procedure", "存储过程", procedureObjectsSQL},
	} {
		rows, err = s.catalogRows(ctx, original, routine.sql)
		if err != nil {
			return nil, err
		}
		parameters, err := s.routineParameters(ctx, original, routine.kind)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			owner := row.text("PACKAGE")
			name, e := routineName(row.text("NAME"), owner)
			if e != nil {
				return nil, e
			}
			object, e := newObject(row, routine.kind, routine.label, name)
			if e != nil {
				return nil, e
			}
			object.SQLSecurity, e = nativeSQLSecurity(row)
			if e != nil {
				return nil, e
			}
			object.ProgramSource = &contract.ProgramSource{Owner: object.Ref, Body: row.optional("SOURCE"), ExternalEngine: row.text("ENGINE"), ExternalModule: row.text("MODULE"), ExternalEntryPoint: row.text("ENTRYPOINT")}
			if owner != "" {
				parent, exists := packages[owner]
				if !exists {
					return nil, contract.ErrUnsupported
				}
				object.ParentObject = parent.Ref
				// Firebird stores the complete enclosing source, not an individual
				// source per member. Preserve that owner explicitly in the snapshot.
				if object.ProgramSource.Body == nil {
					copy := *parent.ProgramSource
					// Enclosing source does not make the member independently
					// creatable. Keep creation SQL on the package snapshot.
					copy.ReconstructedDDL = nil
					object.ProgramSource = &copy
				}
			}
			if owner == "" {
				ddl, err := routineDeclaration(routine.kind, name, object.SQLSecurity, row, parameters[row.text("NAME")])
				if err == nil {
					object.ProgramSource.ReconstructedDDL = &ddl
				} else if !errors.Is(err, contract.ErrUnsupported) {
					return nil, err
				}
			}
			object.Definition = sourceText(object.ProgramSource)
			out = append(out, object)
		}
	}
	for _, kind := range []struct{ kind, label, sql string }{
		{"trigger", "触发器", triggerObjectsSQL}, {"index", "索引", indexObjectsSQL},
	} {
		rows, err = s.catalogRows(ctx, original, kind.sql)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			object, e := newObject(row, kind.kind, kind.label, row.text("NAME"))
			if e != nil {
				return nil, e
			}
			if parent := row.text("RELATION_NAME"); parent != "" {
				ref, exists := relations[parent]
				if !exists {
					return nil, contract.ErrUnsupported
				}
				object.ParentObject = ref
			}
			if kind.kind == "trigger" {
				object.SQLSecurity, e = nativeSQLSecurity(row)
				if e != nil {
					return nil, e
				}
				switch row.text("INACTIVE") {
				case "0":
					object.Status = "ACTIVE"
				case "1":
					object.Status = "INACTIVE"
				default:
					return nil, contract.ErrUnsupported
				}
				object.ProgramSource = &contract.ProgramSource{Owner: object.Ref, Body: row.optional("SOURCE"), ExternalEngine: row.text("ENGINE"), ExternalEntryPoint: row.text("ENTRYPOINT")}
				ddl, err := triggerDeclaration(object, row)
				if err == nil {
					object.ProgramSource.ReconstructedDDL = &ddl
				} else if !errors.Is(err, contract.ErrUnsupported) {
					return nil, err
				}
				object.Definition = sourceText(object.ProgramSource)
			}
			out = append(out, object)
		}
	}
	return out, nil
}

func sourceText(source *contract.ProgramSource) string {
	if source.Header == nil {
		if source.Body != nil {
			return *source.Body
		}
		return ""
	}
	if source.Body == nil {
		return *source.Header
	}
	return *source.Header + "\n\n" + *source.Body
}

const relationObjectsSQL = `SELECT TRIM(TRAILING FROM RDB$RELATION_NAME) AS "NAME",RDB$VIEW_BLR IS NOT NULL AS "IS_VIEW",RDB$VIEW_SOURCE AS "SOURCE",RDB$SQL_SECURITY AS "SQL_SECURITY",RDB$DESCRIPTION AS "DESCRIPTION",TRIM(TRAILING FROM RDB$OWNER_NAME) AS "OWNER" FROM RDB$RELATIONS WHERE COALESCE(RDB$SYSTEM_FLAG,0)=0 ORDER BY RDB$RELATION_NAME`
const packageObjectsSQL = `SELECT TRIM(TRAILING FROM RDB$PACKAGE_NAME) AS "NAME",RDB$PACKAGE_HEADER_SOURCE AS "HEADER",RDB$PACKAGE_BODY_SOURCE AS "BODY",RDB$SQL_SECURITY AS "SQL_SECURITY",RDB$DESCRIPTION AS "DESCRIPTION",TRIM(TRAILING FROM RDB$OWNER_NAME) AS "OWNER" FROM RDB$PACKAGES WHERE COALESCE(RDB$SYSTEM_FLAG,0)=0 ORDER BY RDB$PACKAGE_NAME`
const functionObjectsSQL = `SELECT TRIM(TRAILING FROM RDB$FUNCTION_NAME) AS "NAME",TRIM(TRAILING FROM RDB$PACKAGE_NAME) AS "PACKAGE",RDB$FUNCTION_SOURCE AS "SOURCE",RDB$RETURN_ARGUMENT AS "RETURN_ARGUMENT",RDB$DETERMINISTIC_FLAG=1 AS "DETERMINISTIC",RDB$MODULE_NAME AS "MODULE",TRIM(TRAILING FROM RDB$ENTRYPOINT) AS "ENTRYPOINT",TRIM(TRAILING FROM RDB$ENGINE_NAME) AS "ENGINE",RDB$SQL_SECURITY AS "SQL_SECURITY",RDB$DESCRIPTION AS "DESCRIPTION",TRIM(TRAILING FROM RDB$OWNER_NAME) AS "OWNER" FROM RDB$FUNCTIONS WHERE COALESCE(RDB$SYSTEM_FLAG,0)=0 ORDER BY RDB$PACKAGE_NAME,RDB$FUNCTION_NAME`
const procedureObjectsSQL = `SELECT TRIM(TRAILING FROM RDB$PROCEDURE_NAME) AS "NAME",TRIM(TRAILING FROM RDB$PACKAGE_NAME) AS "PACKAGE",RDB$PROCEDURE_SOURCE AS "SOURCE",RDB$PROCEDURE_INPUTS AS "INPUTS",RDB$PROCEDURE_OUTPUTS AS "OUTPUTS",TRIM(TRAILING FROM RDB$ENTRYPOINT) AS "ENTRYPOINT",TRIM(TRAILING FROM RDB$ENGINE_NAME) AS "ENGINE",RDB$SQL_SECURITY AS "SQL_SECURITY",RDB$DESCRIPTION AS "DESCRIPTION",TRIM(TRAILING FROM RDB$OWNER_NAME) AS "OWNER" FROM RDB$PROCEDURES WHERE COALESCE(RDB$SYSTEM_FLAG,0)=0 ORDER BY RDB$PACKAGE_NAME,RDB$PROCEDURE_NAME`
const triggerObjectsSQL = `SELECT TRIM(TRAILING FROM RDB$TRIGGER_NAME) AS "NAME",TRIM(TRAILING FROM RDB$RELATION_NAME) AS "RELATION_NAME",RDB$TRIGGER_SOURCE AS "SOURCE",RDB$TRIGGER_INACTIVE AS "INACTIVE",RDB$TRIGGER_TYPE AS "TRIGGER_TYPE",RDB$TRIGGER_SEQUENCE AS "POSITION",TRIM(TRAILING FROM RDB$ENGINE_NAME) AS "ENGINE",TRIM(TRAILING FROM RDB$ENTRYPOINT) AS "ENTRYPOINT",RDB$SQL_SECURITY AS "SQL_SECURITY",RDB$DESCRIPTION AS "DESCRIPTION" FROM RDB$TRIGGERS WHERE COALESCE(RDB$SYSTEM_FLAG,0)=0 ORDER BY RDB$TRIGGER_NAME`
const indexObjectsSQL = `SELECT TRIM(TRAILING FROM I.RDB$INDEX_NAME) AS "NAME",TRIM(TRAILING FROM I.RDB$RELATION_NAME) AS "RELATION_NAME",I.RDB$DESCRIPTION AS "DESCRIPTION" FROM RDB$INDICES I JOIN RDB$RELATIONS R ON R.RDB$RELATION_NAME=I.RDB$RELATION_NAME WHERE COALESCE(I.RDB$SYSTEM_FLAG,0)=0 AND COALESCE(R.RDB$SYSTEM_FLAG,0)=0 ORDER BY I.RDB$INDEX_NAME`
