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

	_ "github.com/amsokol/ignite-go-client/sql"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/engines/ignite3sql"
)

// igniteDialect uses Apache Ignite 2's binary SQL protocol. The cache name is
// retained as the profile database identity and PUBLIC is the SQL namespace.
type igniteDialect struct{}

func (igniteDialect) open(p connections.Profile, password string, _ func(context.Context, string, string) (net.Conn, error)) (*sql.DB, error) {
	if p.Host == "" || p.Port == 0 || p.Database == "" {
		return nil, connections.ErrInvalid
	}
	u := url.URL{Scheme: "tcp", Host: net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), Path: "/" + p.Database}
	q := u.Query()
	q.Set("version", "1.1.0")
	q.Set("username", p.Username)
	q.Set("password", password)
	q.Set("timeout", "10000")
	if p.TLSMode != "disable" {
		q.Set("tls", "yes")
		q.Set("tls-insecure-skip-verify", strconv.FormatBool(p.TLSMode == "require"))
	}
	u.RawQuery = q.Encode()
	return sql.Open("ignite", u.String())
}

// Ignite 3 has a separate thin protocol and a different system catalog.
type ignite3Dialect struct{ igniteDialect }

func (ignite3Dialect) open(p connections.Profile, password string, _ func(context.Context, string, string) (net.Conn, error)) (*sql.DB, error) {
	if p.Host == "" || p.Port == 0 || p.Database == "" {
		return nil, connections.ErrInvalid
	}
	return ignite3sql.Open(p.Host, int(p.Port), p.Username, password, p.TLSMode)
}
func (ignite3Dialect) setSchema(_ context.Context, c *sql.Conn, schema string) error {
	return c.Raw(func(raw any) error {
		target, ok := raw.(interface{ SetSchema(string) })
		if !ok {
			return contract.ErrUnsupported
		}
		target.SetSchema(schema)
		return nil
	})
}

func (ignite3Dialect) schemas(ctx context.Context, q queryer) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT SCHEMA FROM SYSTEM.TABLES WHERE SCHEMA <> 'SYSTEM' UNION SELECT 'PUBLIC' ORDER BY SCHEMA`)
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
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return []string{"PUBLIC"}, nil
	}
	return out, nil
}

func (ignite3Dialect) objects(ctx context.Context, q queryer, schema string) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT NAME, 'table' FROM SYSTEM.TABLES WHERE SCHEMA=? ORDER BY NAME`, schema)
}

func (ignite3Dialect) structure(ctx context.Context, _ *Session, q queryer, o contract.ObjectRef) (contract.Table, error) {
	t := contract.Table{Object: o}
	// Use the native per-column flag. Parsing rendered index names loses quoted key names.
	rows, err := q.QueryContext(ctx, `SELECT COLUMN_NAME, TYPE, NULLABLE, PK_COLUMN_ORDINAL IS NOT NULL FROM SYSTEM.TABLE_COLUMNS WHERE SCHEMA=? AND TABLE_NAME=? ORDER BY COLUMN_ORDINAL`, o.Schema, o.Name)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var f contract.Field
		if err := rows.Scan(&f.Name, &f.DatabaseType, &f.Nullable, &f.Primary); err != nil {
			return t, err
		}
		if f.Primary {
			t.Key = append(t.Key, f.Name)
		}
		t.Columns = append(t.Columns, f)
	}
	if err := rows.Err(); err != nil {
		return t, err
	}
	if len(t.Columns) == 0 {
		return t, errors.New("object absent")
	}
	t.Editable = igniteEditable(t)
	return t, nil
}

func (igniteDialect) catalog(name string) string { return name }
func (igniteDialect) namespace(schema string) error {
	if schema == "" || !sqltext.ValidName(schema) {
		return errors.New("invalid Ignite schema")
	}
	return nil
}
func (igniteDialect) argument(int) string                                { return "?" }
func (igniteDialect) setSchema(context.Context, *sql.Conn, string) error { return nil }
func (igniteDialect) comparison(_ contract.Field, left, right string) string {
	return "(" + left + " = " + right + " OR (" + left + " IS NULL AND " + right + " IS NULL))"
}

func (igniteDialect) schemas(ctx context.Context, q queryer) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT SCHEMA_NAME FROM INFORMATION_SCHEMA.SCHEMATA WHERE SCHEMA_NAME NOT LIKE 'SYS%' AND SCHEMA_NAME <> 'INFORMATION_SCHEMA' ORDER BY SCHEMA_NAME`)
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
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return []string{"PUBLIC"}, nil
	}
	return out, nil
}

func (igniteDialect) objects(ctx context.Context, q queryer, schema string) (*sql.Rows, error) {
	return q.QueryContext(ctx, `SELECT TABLE_NAME, CASE WHEN TABLE_TYPE='VIEW' THEN 'view' ELSE 'table' END FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA=? AND TABLE_TYPE IN ('TABLE','VIEW') AND TABLE_NAME NOT IN ('_KEY','_VAL') ORDER BY TABLE_NAME`, schema)
}

func (igniteDialect) structure(ctx context.Context, _ *Session, q queryer, o contract.ObjectRef) (contract.Table, error) {
	t := contract.Table{Object: o}
	var tableType string
	typeRows, err := q.QueryContext(ctx, `SELECT TABLE_TYPE FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA=? AND TABLE_NAME=?`, o.Schema, o.Name)
	if err != nil {
		return t, err
	}
	if !typeRows.Next() {
		typeRows.Close()
		return t, errors.New("object absent")
	}
	if err := typeRows.Scan(&tableType); err != nil {
		typeRows.Close()
		return t, err
	}
	typeRows.Close()
	if strings.EqualFold(tableType, "VIEW") {
		t.Object.Kind = "view"
	}
	rows, err := q.QueryContext(ctx, `SELECT COLUMN_NAME, TYPE_NAME, IS_NULLABLE, COLUMN_DEFAULT FROM INFORMATION_SCHEMA.COLUMNS WHERE TABLE_SCHEMA=? AND TABLE_NAME=? AND COLUMN_NAME NOT IN ('_KEY','_VAL') ORDER BY ORDINAL_POSITION`, o.Schema, o.Name)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var f contract.Field
		var nullable string
		var def any
		if err := rows.Scan(&f.Name, &f.DatabaseType, &nullable, &def); err != nil {
			return t, err
		}
		f.Nullable = strings.EqualFold(nullable, "YES")
		if def != nil {
			v := strings.TrimSpace(strings.Trim(fmt.Sprint(def), "\""))
			f.Default = &v
		}
		t.Columns = append(t.Columns, f)
	}
	if err := rows.Err(); err != nil {
		return t, err
	}
	if t.Object.Kind != "table" {
		return t, nil
	}
	// The H2 compatibility index names the synthetic _KEY, even for tables
	// with multiple visible key columns. Resolve only visible PK properties.
	keys, err := q.QueryContext(ctx, `SELECT COLUMN_NAME FROM SYS.TABLE_COLUMNS WHERE SCHEMA_NAME=? AND TABLE_NAME=? AND PK AND COLUMN_NAME NOT IN ('_KEY','_VAL')`, o.Schema, o.Name)
	if err != nil {
		return t, err
	}
	defer keys.Close()
	names := map[string]bool{}
	for keys.Next() {
		var name string
		if err := keys.Scan(&name); err != nil {
			return t, err
		}
		names[name] = true
	}
	if err := keys.Err(); err != nil {
		return t, err
	}
	for i, f := range t.Columns {
		if names[f.Name] {
			t.Columns[i].Primary = true
			t.Columns[i].Nullable = false
			t.Key = append(t.Key, f.Name)
		}
	}
	if len(t.Key) != len(names) {
		return contract.Table{}, connections.ErrInvalid
	}
	t.Editable = igniteEditable(t)
	return t, nil
}

var _ dialectStrategy = igniteDialect{}
