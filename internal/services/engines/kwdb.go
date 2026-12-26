package engines

import (
	"context"
	"database/sql"
	"errors"
	"net"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// KWDB uses the PostgreSQL wire protocol, with a separate virtual system schema.
type kwdbDialect struct{ postgresDialect }

func (kwdbDialect) open(p connections.Profile, password string, dial func(context.Context, string, string) (net.Conn, error)) (*sql.DB, error) {
	cfg, err := postgresConfig(p, password, dial)
	if err != nil {
		return nil, err
	}
	// KWDB treats quotes in the startup search_path as literal characters.
	// SET accepts quoted identifiers and fails if the schema is absent.
	delete(cfg.RuntimeParams, "search_path")
	schema := p.PostgreSQLOptions.DefaultSchema
	if schema == "" {
		return stdlib.OpenDB(*cfg), nil
	}
	return stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET search_path TO "+quote(schema))
		return err
	})), nil
}

func (kwdbDialect) schemas(ctx context.Context, q queryer) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT schema_name FROM information_schema.schemata WHERE catalog_name=current_database() AND schema_name NOT IN ('pg_catalog','information_schema','kwdb_internal') ORDER BY schema_name LIMIT 50001`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		if len(names) >= postgresBrowseObjectLimit {
			return nil, errors.New("KWDB schema metadata limit exceeded")
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// KWDB exposes the Cockroach-style SHOW metadata surface.  Its PostgreSQL
// catalog is intentionally incomplete, so the shared PostgreSQL structure
// reader would probe columns and index fields that do not exist on KWDB.
func (kwdbDialect) objects(ctx context.Context, q queryer, schema string) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT table_name,CASE WHEN table_type='BASE TABLE' THEN 'table' ELSE 'view' END FROM information_schema.tables WHERE table_catalog=current_database() AND table_schema=$1 ORDER BY table_name`, schema)
}

func (kwdbDialect) structure(ctx context.Context, s *Session, q queryer, o contract.ObjectRef) (contract.Table, error) {
	return s.cockroachStructure(ctx, q, o)
}
