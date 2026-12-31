package engines

import (
	"context"
	"database/sql"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// Kyuubi (Spark SQL) and Impala expose HiveServer2 Thrift. USE affects
// only the physical SQL document that requested the database change.
type hiveSourceDialect struct {
	hiveDialect
	kind connections.Kind
}

func (d hiveSourceDialect) setSchema(ctx context.Context, c *sql.Conn, schema string) error {
	if err := d.namespace(schema); err != nil {
		return err
	}
	_, err := c.ExecContext(ctx, "USE "+quoteFor(d.kind, schema))
	return err
}

// Spark SHOW TABLES includes views. The third column marks temporary objects
// which are private to the listing session and cannot identify shared tables.
func (s *Session) hiveSourceObjects(ctx context.Context, n contract.NamespaceRef) ([]contract.Object, error) {
	if err := s.check(n.Object("table", "_")); err != nil {
		return nil, err
	}
	ctx, done := s.requestContext(ctx)
	defer done()
	views := map[string]bool{}
	var result []contract.Object
	for _, list := range []string{"SHOW VIEWS IN ", "SHOW TABLES IN "} {
		rows, err := s.db.QueryContext(ctx, list+quoteFor(s.kind, n.Schema))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var name string
			db := n.Schema
			var temp bool
			if s.kind == connections.Impala {
				err = rows.Scan(&name)
			} else {
				err = rows.Scan(&db, &name, &temp)
			}
			if err != nil {
				rows.Close()
				return nil, err
			}
			if temp {
				continue
			}
			if db != n.Schema || !sqltext.ValidName(name) {
				rows.Close()
				return nil, connections.ErrInvalid
			}
			if list == "SHOW VIEWS IN " {
				views[name] = true
				continue
			}
			kind := "table"
			if views[name] {
				kind = "view"
			}
			result = append(result, contract.Object{Ref: n.Object(kind, name)})
		}
		if err = rows.Err(); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (hiveSourceDialect) structure(ctx context.Context, s *Session, q queryer, o contract.ObjectRef) (contract.Table, error) {
	if !sqltext.ValidName(o.Name) || o.Kind != "table" && o.Kind != "view" {
		return contract.Table{}, connections.ErrInvalid
	}
	t, err := describeHiveTable(ctx, q, o, qualifiedFor(s.kind, o))
	if err != nil {
		return t, err
	}
	rows, err := q.QueryContext(ctx, "SHOW CREATE TABLE "+qualifiedFor(s.kind, o))
	if err != nil {
		return t, err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err = rows.Scan(&line); err != nil {
			return t, err
		}
		lines = append(lines, line)
	}
	if err = rows.Err(); err != nil {
		return t, err
	}
	t.Definition = strings.Join(lines, "\n")
	// Name-only inspector requests start with a table placeholder. Use the
	// server's DDL to recover the actual object type for those requests.
	switch {
	case strings.HasPrefix(t.Definition, "CREATE VIEW "):
		t.Object.Kind = "view"
	case strings.HasPrefix(t.Definition, "CREATE TABLE "), strings.HasPrefix(t.Definition, "CREATE EXTERNAL TABLE "):
		t.Object.Kind = "table"
	default:
		return t, connections.ErrNotFound
	}
	return t, nil
}
