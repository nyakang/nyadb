package schemaagent

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataReads() contract.DataReads {
	return contract.DataReads{AdvancedLoader: s.page, Count: s.count, TableMetadata: s.lookup, TableInfo: s.tableInfo}
}
func (s *Session) DataFilterModes() []string {
	return []string{"equal", "not_equal", "less", "greater", "is_null", "is_not_null"}
}

func (s *Session) lookup(ctx context.Context, id int64, schema, name string) (*contract.TableStructure, error) {
	o, err := s.dataObject(ctx, id, schema, name, contract.ObjectRef{})
	if err != nil {
		return nil, err
	}
	return s.columns(ctx, o)
}
func (s *Session) tableInfo(ctx context.Context, id int64, schema, name string) (*contract.TableInfo, error) {
	t, err := s.lookup(ctx, id, schema, name)
	if err != nil {
		return nil, err
	}
	return &contract.TableInfo{Database: schema, Name: name, Engine: t.Engine, Kind: t.Kind}, nil
}

// Vastbase B mode interprets backslashes even with standard_conforming_strings
// enabled. Avoid placing such values inside SQL string literals.
func pgText(value string) string {
	if strings.Contains(value, `\`) {
		return pgEncodedText(value)
	}
	return literal(value)
}

func pgEncodedText(value string) string {
	return "pg_catalog.convert_from(pg_catalog.decode('" + hex.EncodeToString([]byte(value)) + "','hex'),'UTF8')"
}

func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func (s *Session) target(o contract.ObjectRef) string {
	qualifier := s.qualifier(o.Namespace())
	// MySQL mode parses the first identifier as the database, not the
	// owner in systables. Never switch databases based on the owner.
	if s.desc.Kind == connections.GBase8s {
		qualifier = o.Catalog
	}
	return s.ident(qualifier) + "." + s.ident(o.Name)
}

func (s *Session) count(ctx context.Context, id int64, schema, name string) (int64, error) {
	t, err := s.lookup(ctx, id, schema, name)
	if err != nil {
		return 0, err
	}
	set, err := s.dataQuery(ctx, "SELECT COUNT(*) FROM "+s.target(t.Object), 1)
	if err != nil {
		return 0, err
	}
	if len(set.Rows) != 1 || len(set.Columns) != 1 || set.Rows[0][0].Kind != contract.Integer {
		return 0, agentbridge.ErrProtocol
	}
	n, err := strconv.ParseInt(set.Rows[0][0].Text, 10, 64)
	if err != nil || n < 0 {
		return 0, agentbridge.ErrProtocol
	}
	return n, nil
}

func gridKind(typ string) contract.CellKind {
	base, _, _ := strings.Cut(typ, "(")
	switch strings.ToUpper(base) {
	case "INT2", "INT4", "INT8", "INTEGER", "INT", "SMALLINT", "SHORT", "TINYINT", "BIGINT":
		return contract.Integer
	case "CHARACTER VARYING", "CHAR", "VARCHAR", "VARCHAR2", "NCHAR", "NVARCHAR", "NVARCHAR2":
		return contract.Text
	case "DECIMAL", "NUMERIC", "NUMBER":
		return contract.Decimal
	case "REAL", "DOUBLE", "FLOAT":
		return contract.Floating
	case "DATE", "TIMESTAMP", "TIME":
		return contract.DateTime
	case "BOOLEAN":
		return contract.Boolean
	}
	return ""
}

func (s *Session) page(ctx context.Context, id int64, schema, name string, opt contract.DataOptions) (*contract.DataPage, error) {
	started := time.Now()
	if opt.Offset < 0 || opt.Offset > 1<<31-1 || opt.Limit < 1 || opt.Limit > contract.DataMaxPageSize {
		return nil, contract.ErrDataPage
	}
	if opt.After != nil || opt.UseKeyset {
		return nil, contract.ErrUnsupported
	}
	o, err := s.dataObject(ctx, id, schema, name, opt.Object)
	if err != nil {
		return nil, err
	}
	t, err := s.columns(ctx, o)
	if err != nil {
		return nil, err
	}
	if len(t.Columns) > 512 {
		return nil, contract.ErrDataPage
	}
	dialect := agentbridge.GridDialect{
		Ident: s.ident, Target: s.target, Kind: gridKind, Query: s.dataQuery, EditScope: s.editScope,
		Preview: func(expr string) string { return "SUBSTRING(src." + expr + ",1,1025) AS " + expr },
		Paginate: func(body string, offset int64, limit int) string {
			return fmt.Sprintf("SELECT %s LIMIT %d OFFSET %d", body, limit, offset)
		},
	}
	if s.desc.Kind == connections.GBase8a {
		dialect.CatalogOnly = true
		dialect.TextLiteral = gbaseText
		dialect.UnenforcedKeys = true
	}
	if s.desc.Kind == connections.UXDB {
		// Map values for the grid without replacing native types in the inspector.
		dialect.Kind = func(typ string) contract.CellKind {
			switch strings.ToLower(typ) {
			case "name", "text", `"char"`:
				return contract.Text
			case "oid":
				return contract.Integer
			}
			return gridKind(typ)
		}
	} else if s.desc.Kind == connections.Cache {
		dialect.Paginate = func(body string, offset int64, limit int) string {
			inner := fmt.Sprintf("SELECT TOP %d %s", offset+int64(limit), body)
			if offset == 0 {
				return inner
			}
			return fmt.Sprintf("SELECT * FROM (%s) WHERE %%VID > %d", inner, offset)
		}
	} else if s.desc.Kind == connections.GBase8s {
		// SUBSTR('',1,n) returns NULL. Preserve empty text in row snapshots.
		dialect.Preview = func(expr string) string {
			return fmt.Sprintf("CASE WHEN OCTET_LENGTH(src.%[1]s)=0 THEN src.%[1]s ELSE SUBSTR(src.%[1]s,1,1025) END AS %[1]s", expr)
		}
		dialect.Paginate = func(body string, offset int64, limit int) string {
			return fmt.Sprintf("SELECT SKIP %d FIRST %d %s", offset, limit, body)
		}
	} else if s.mode != "" && s.desc.Kind != connections.Vertica {
		dialect.TextLiteral = pgText
	}
	return dialect.LoadGrid(ctx, t, opt, started)
}
