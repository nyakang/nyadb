package schemaagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

var ordinaryName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// The column RPC alone cannot establish table incarnation, virtual columns
// or whether the primary constraint is enabled. Recheck on the writer too.
func (s *Session) editScope(ctx context.Context, t *contract.TableStructure) (string, error) {
	return s.checkEditScope(ctx, t, nil)
}

func (s *Session) checkEditScope(ctx context.Context, t *contract.TableStructure, mutation *agentbridge.GridMutation) (string, error) {
	if !s.desc.Capabilities.EditableTables || t.Object.Kind != "table" || !s.editName(t.Object.Schema) || !s.editName(t.Name) {
		return "", nil
	}
	key := ""
	for _, c := range t.Columns {
		if (s.desc.Kind == connections.Oscar || s.mode != "") && c.Default != nil {
			return "", nil
		}
		if !s.editName(c.Name) || c.Generated || c.Extra != "" {
			return "", nil
		}
		if c.Key == "PRI" {
			if key != "" || c.Nullable || c.ValueKind != contract.Integer {
				return "", nil
			}
			key = c.Name
		}
		switch c.DataType {
		case "INTEGER", "BIGINT", "SMALLINT":
		case "BOOLEAN":
			if s.desc.Kind != connections.Xugu {
				return "", nil
			}
		case "VARCHAR":
			if c.CharacterMaxLength == nil || *c.CharacterMaxLength < 1 || *c.CharacterMaxLength > 1024 {
				return "", nil
			}
		case "NUMBER", "NUMERIC", "DECIMAL":
			if c.NumericPrecision == nil || c.NumericScale == nil || *c.NumericPrecision < 1 || *c.NumericPrecision > 18 || *c.NumericScale < 0 || *c.NumericScale > *c.NumericPrecision {
				return "", nil
			}
		default:
			return "", nil
		}
	}
	if key == "" {
		return "", nil
	}
	if s.desc.Kind == connections.Cache {
		return s.cacheEditScope(ctx, t, key, mutation)
	}
	sql := `SELECT t.TABLE_ID,c.COL_NAME,c.IS_SERIAL,c.IS_VIRTUAL,c.IS_HIDE,c.DELETED,c.ON_NULL,k.DEFINE
 FROM ALL_COLUMNS c JOIN ALL_TABLES t ON t.DB_ID=c.DB_ID AND t.TABLE_ID=c.TABLE_ID
 JOIN ALL_SCHEMAS s ON s.DB_ID=t.DB_ID AND s.SCHEMA_ID=t.SCHEMA_ID
 JOIN ALL_CONSTRAINTS k ON k.DB_ID=t.DB_ID AND k.TABLE_ID=t.TABLE_ID
 WHERE t.DB_ID=CURRENT_DB_ID AND t.IS_SYS=FALSE AND t.TEMP_TYPE=0
 AND k.CONS_TYPE='P' AND k.ENABLE=TRUE AND k.VALID=TRUE
 AND s.SCHEMA_NAME=` + literal(t.Object.Schema) + " AND t.TABLE_NAME=" + literal(t.Name) + " ORDER BY c.COL_NO"
	if s.desc.Kind == connections.Vertica {
		sql = verticaKeySQL(t.Object)
	} else if s.desc.Kind == connections.GBase8s {
		sql = gbase8sKeySQL(t.Object) + ` AND NOT EXISTS(SELECT 1 FROM systriggers tr WHERE tr.tabid=t.tabid)
 AND EXISTS(SELECT 1 FROM sysmaster.sysdatabases d WHERE d.is_logging=1 AND d.is_case_insens=0 AND d.name=` + literal(s.catalog) + ")"
	} else if s.mode != "" {
		sql = pgKeySQL(t.Object)
	} else if s.desc.Kind == connections.Oscar {
		sql = oscarKeySQL(t.Object)
	} else if s.desc.Kind == connections.YashanDB {
		sql = `SELECT a.OBJECT_ID,c.COLUMN_NAME,c.IDENTITY_COLUMN,c.USER_GENERATED,c.HIDDEN_COLUMN,c.VIRTUAL_COLUMN,c.DEFAULT_ON_NULL,c.CHAR_USED,k.COLUMN_NAME
 FROM ALL_TAB_COLS c JOIN ALL_OBJECTS a ON a.OWNER=c.OWNER AND a.OBJECT_NAME=c.TABLE_NAME AND a.OBJECT_TYPE='TABLE'
 JOIN ALL_CONSTRAINTS p ON p.OWNER=c.OWNER AND p.TABLE_NAME=c.TABLE_NAME
 JOIN ALL_CONS_COLUMNS k ON k.OWNER=p.OWNER AND k.CONSTRAINT_NAME=p.CONSTRAINT_NAME AND k.TABLE_NAME=p.TABLE_NAME
 WHERE p.CONSTRAINT_TYPE='P' AND p.STATUS='ENABLED' AND p.VALIDATED='VALIDATED'
 AND c.OWNER=` + literal(t.Object.Schema) + " AND c.TABLE_NAME=" + literal(t.Name) + " ORDER BY c.COLUMN_ID"
	}
	set, err := s.dataQuery(ctx, sql, 513)
	if err != nil {
		// A missing catalog privilege must not prevent an ordinary table read.
		if missingCatalogAccess(ctx, err) {
			return "", nil
		}
		return "", err
	}
	if s.mode != "" {
		if len(set.Rows) != 1 || len(set.Columns) != 3 || set.Rows[0][0].Kind != contract.Integer || !s.pgColumnMatches(set.Rows[0][1].Text, key) || set.Rows[0][2].Kind != contract.Integer {
			return "", nil
		}
		if mutation != nil {
			writeGuard := pgWriteGuard
			if s.desc.Kind == connections.Vertica {
				writeGuard = verticaWriteGuard
			} else if s.desc.Kind == connections.GBase8s {
				writeGuard = gbase8sGuard
			}
			guard, err := writeGuard(sql, set.Rows[0][0].Text, set.Rows[0][2].Text)
			if err != nil {
				return "", agentbridge.ErrProtocol
			}
			mutation.Guard = guard
		}
		return scopeDigest(s.owner, t, set.Rows)
	}
	if s.desc.Kind == connections.Oscar {
		if len(set.Rows) != 1 || len(set.Columns) != 2 || set.Rows[0][0].Kind != contract.Integer || set.Rows[0][1].Text != key {
			return "", nil
		}
		return scopeDigest(s.owner, t, set.Rows)
	}
	if len(set.Rows) != len(t.Columns) {
		return "", nil
	}
	for i, row := range set.Rows {
		c := t.Columns[i]
		if len(row) < 8 || row[0].Kind != contract.Integer || row[0].Text != set.Rows[0][0].Text || row[1].Text != c.Name {
			return "", nil
		}
		if s.desc.Kind == connections.YashanDB {
			if len(row) != 9 || row[2].Text != "N" || row[3].Text != "Y" || row[4].Text != "NO" || row[5].Text != "NO" || row[6].Text != "N" || c.DataType == "VARCHAR" && row[7].Text != "B" || row[8].Text != key {
				return "", nil
			}
		} else {
			if len(row) != 8 || row[2].Text != "false" || row[6].Text != "0" || row[7].Text != quote(key) {
				return "", nil
			}
			for _, flag := range row[3:6] {
				if flag.Kind != contract.Null && flag.Text != "false" {
					return "", nil
				}
			}
		}
	}
	return scopeDigest(s.owner, t, set.Rows)
}

func missingCatalogAccess(ctx context.Context, err error) bool {
	var remote *agentbridge.RemoteError
	return errors.As(err, &remote) && remote.SessionDisposition == "keep" && ctx.Err() == nil
}

func scopeDigest(owner string, t *contract.TableStructure, rows [][]contract.Cell) (string, error) {
	raw, err := json.Marshal([]any{owner, t.Object, t.Columns, rows})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}
