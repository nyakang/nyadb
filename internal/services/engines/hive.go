package engines

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
	_ "github.com/nyakang/nyadb/internal/services/hive/sql"
)

// hiveDialect uses HiveServer2 through the native Go Thrift client adapter.
// Hive databases are namespaces and tables are ordinary SQL objects. Hive
// does not expose a portable schema-setting command, so each statement is
// qualified by the workbench's captured database where required.
type hiveDialect struct{}

func (hiveDialect) open(p connections.Profile, password string, _ func(context.Context, string, string) (net.Conn, error)) (*sql.DB, error) {
	if p.Host == "" || p.Port == 0 || p.Database == "" {
		return nil, connections.ErrInvalid
	}
	u := url.URL{Scheme: "hive", Host: net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), Path: "/" + p.Database}
	q := u.Query()
	q.Set("user", p.Username)
	q.Set("password", password)
	if p.Kind == connections.Impala {
		if password != "" {
			return nil, connections.ErrInvalid
		}
		u.Scheme = "impala"
		q.Set("auth", "NOSASL")
	} else {
		q.Set("auth", "NONE")
	}
	if p.Kind == connections.Kyuubi {
		// The first session can start a Spark SQL engine before returning.
		q.Set("connect_timeout", "120")
	} else {
		q.Set("connect_timeout", "15")
	}
	if p.TLSMode != "disable" {
		q.Set("tls", "yes")
		q.Set("tls_insecure_skip_verify", strconv.FormatBool(p.TLSMode == "require"))
	}
	u.RawQuery = q.Encode()
	return sql.Open("hive", u.String())
}

func (hiveDialect) catalog(name string) string { return name }
func (hiveDialect) namespace(schema string) error {
	if schema == "" || !sqltext.ValidName(schema) {
		return errors.New("invalid Hive database")
	}
	return nil
}
func (hiveDialect) argument(int) string                                { return "?" }
func (hiveDialect) setSchema(context.Context, *sql.Conn, string) error { return nil }
func (hiveDialect) comparison(_ contract.Field, left, right string) string {
	return "(" + left + " = " + right + " OR (" + left + " IS NULL AND " + right + " IS NULL))"
}

func (hiveDialect) schemas(ctx context.Context, q queryer) ([]string, error) {
	rows, err := q.QueryContext(ctx, "SHOW DATABASES")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		if name != "" && !strings.EqualFold(name, "information_schema") {
			out = append(out, name)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return []string{"default"}, nil
	}
	return out, nil
}

func (hiveDialect) objects(ctx context.Context, q queryer, schema string) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT TABLE_NAME, TABLE_TYPE FROM information_schema.tables WHERE TABLE_SCHEMA=? ORDER BY TABLE_NAME`, schema)
}

func (hiveDialect) structure(ctx context.Context, s *Session, q queryer, o contract.ObjectRef) (contract.Table, error) {
	return describeHiveTable(ctx, q, o, qualifiedFor(s.kind, o))
}

func describeHiveTable(ctx context.Context, q queryer, o contract.ObjectRef, name string) (contract.Table, error) {
	t := contract.Table{Object: o}
	rows, err := q.QueryContext(ctx, "DESCRIBE "+name)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, typ, comment sql.NullString
		if err := rows.Scan(&name, &typ, &comment); err != nil {
			return t, err
		}
		column := strings.TrimSpace(name.String)
		if column == "# Partition Information" {
			break
		}
		if !name.Valid || column == "" || strings.HasPrefix(column, "#") || strings.HasPrefix(column, "--") {
			continue
		}
		f := contract.Field{Name: column, DatabaseType: strings.TrimSpace(typ.String), Nullable: true}
		t.Columns = append(t.Columns, f)
	}
	if err := rows.Err(); err != nil {
		return t, err
	}
	// Hive tables do not guarantee a primary key. They can still be queried
	// and exported, but row editing remains disabled without a reliable key.
	t.Editable = false
	if len(t.Columns) == 0 {
		return t, fmt.Errorf("Hive object absent")
	}
	return t, nil
}

var _ dialectStrategy = hiveDialect{}

// sparkDialect speaks Spark SQL's HiveServer2-compatible Thrift endpoint.
// Spark has the same bounded SQL and DESCRIBE surface as Hive for the shared
// workbench contract, while retaining a separate profile and descriptor.
type sparkDialect struct{ hiveDialect }

func (sparkDialect) open(p connections.Profile, password string, dial func(context.Context, string, string) (net.Conn, error)) (*sql.DB, error) {
	return hiveDialect{}.open(p, password, dial)
}

var _ dialectStrategy = sparkDialect{}
