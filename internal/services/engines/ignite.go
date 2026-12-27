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
	_ "github.com/yo000/ignite3-go-client/sql"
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

// ignite3Dialect speaks Ignite 3's versioned thin SQL protocol. Its catalog
// and INFORMATION_SCHEMA layout intentionally share the neutral metadata
// implementation with Ignite 2, while the driver and protocol version remain
// independent so a profile can never silently downgrade to Ignite 2.
type ignite3Dialect struct{ igniteDialect }

func (ignite3Dialect) open(p connections.Profile, password string, _ func(context.Context, string, string) (net.Conn, error)) (*sql.DB, error) {
	if p.Host == "" || p.Port == 0 || p.Database == "" {
		return nil, connections.ErrInvalid
	}
	u := url.URL{Scheme: "tcp", Host: net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))), Path: "/" + p.Database}
	q := u.Query()
	q.Set("version", "3.0.0")
	q.Set("username", p.Username)
	q.Set("password", password)
	q.Set("timeout", "10000")
	if p.TLSMode != "disable" {
		q.Set("tls", "yes")
		q.Set("tls-insecure-skip-verify", strconv.FormatBool(p.TLSMode == "require"))
	}
	u.RawQuery = q.Encode()
	return sql.Open("ignite3", u.String())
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
	return q.QueryContext(ctx, `SELECT NAME, 'TABLE' FROM SYSTEM.TABLES WHERE SCHEMA=? ORDER BY NAME`, schema)
}

func (ignite3Dialect) structure(ctx context.Context, _ *Session, q queryer, o contract.ObjectRef) (contract.Table, error) {
	t := contract.Table{Object: o}
	var tableID int64
	tableRows, err := q.QueryContext(ctx, `SELECT ID FROM SYSTEM.TABLES WHERE SCHEMA=? AND NAME=?`, o.Schema, o.Name)
	if err != nil {
		return t, err
	}
	if !tableRows.Next() {
		tableRows.Close()
		return t, errors.New("object absent")
	}
	if err := tableRows.Scan(&tableID); err != nil {
		tableRows.Close()
		return t, err
	}
	tableRows.Close()
	rows, err := q.QueryContext(ctx, `SELECT COLUMN_NAME, TYPE, NULLABLE, PREC, SCALE, LENGTH FROM SYSTEM.TABLE_COLUMNS WHERE SCHEMA=? AND TABLE_NAME=? ORDER BY COLUMN_NAME`, o.Schema, o.Name)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var f contract.Field
		var nullable bool
		var precision, scale, length int64
		if err := rows.Scan(&f.Name, &f.DatabaseType, &nullable, &precision, &scale, &length); err != nil {
			return t, err
		}
		f.Nullable = nullable
		t.Columns = append(t.Columns, f)
	}
	if err := rows.Err(); err != nil {
		return t, err
	}
	// Ignite 3 exposes primary-key columns through SYSTEM.INDEXES. The
	// built-in primary index is unique and carries the table id and column list.
	var indexColumns string
	indexRows, indexErr := q.QueryContext(ctx, `SELECT COLUMNS FROM SYSTEM.INDEXES WHERE TABLE_ID=? AND IS_UNIQUE=true AND INDEX_NAME LIKE '%_PK' ORDER BY INDEX_ID LIMIT 1`, tableID)
	if indexErr == nil && indexRows.Next() {
		indexErr = indexRows.Scan(&indexColumns)
	}
	if indexRows != nil {
		indexRows.Close()
	}
	err = indexErr
	if err == nil {
		for _, key := range strings.FieldsFunc(indexColumns, func(r rune) bool { return r == ',' || r == ' ' || r == '"' }) {
			for i := range t.Columns {
				if strings.EqualFold(t.Columns[i].Name, key) {
					t.Columns[i].Primary = true
				}
			}
			t.Key = append(t.Key, key)
		}
	}
	t.Editable = o.Kind == "table" && len(t.Key) > 0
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
	keys, err := q.QueryContext(ctx, `SELECT COLUMN_NAME FROM INFORMATION_SCHEMA.INDEXES WHERE TABLE_SCHEMA=? AND TABLE_NAME=? AND INDEX_TYPE_NAME='PRIMARY KEY' ORDER BY INDEX_NAME, ORDINAL_POSITION`, o.Schema, o.Name)
	if err == nil {
		defer keys.Close()
		for keys.Next() {
			var name string
			if keys.Scan(&name) == nil {
				t.Key = append(t.Key, name)
			}
		}
	}
	t.Editable = o.Kind == "table" && len(t.Key) > 0
	return t, nil
}

var _ dialectStrategy = igniteDialect{}
