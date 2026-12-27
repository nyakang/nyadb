package engines

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"strings"

	"github.com/exasol/exasol-driver-go"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// exasolDialect uses Exasol's native database/sql driver. Exasol schemas are
// the workbench namespaces, while the profile database remains the server DB.
type exasolDialect struct{}

func (exasolDialect) open(p connections.Profile, password string, _ func(context.Context, string, string) (net.Conn, error)) (*sql.DB, error) {
	if p.Host == "" || p.Port == 0 || p.Database == "" || p.Username == "" {
		return nil, connections.ErrInvalid
	}
	builder := exasol.NewConfig(p.Username, password).Host(p.Host).Port(int(p.Port)).Schema("").Autocommit(true)
	if p.TLSMode == "disable" {
		builder.Encryption(false)
	} else {
		builder.Encryption(true).ValidateServerCertificate(p.TLSMode == "verify-full")
	}
	return sql.Open("exasol", builder.String())
}

func (exasolDialect) catalog(name string) string { return name }
func (exasolDialect) namespace(schema string) error {
	if schema == "" || !sqltext.ValidName(schema) {
		return errors.New("invalid Exasol schema")
	}
	return nil
}
func (exasolDialect) argument(int) string { return "?" }
func (exasolDialect) setSchema(ctx context.Context, conn *sql.Conn, schema string) error {
	_, err := conn.ExecContext(ctx, "OPEN SCHEMA "+quote(schema))
	return err
}
func (exasolDialect) comparison(_ contract.Field, left, right string) string {
	return "(" + left + " = " + right + " OR (" + left + " IS NULL AND " + right + " IS NULL))"
}
func (exasolDialect) schemas(ctx context.Context, q queryer) ([]string, error) {
	rows, err := q.QueryContext(ctx, "SELECT SCHEMA_NAME FROM EXA_ALL_SCHEMAS ORDER BY SCHEMA_NAME")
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
		if name != "" {
			out = append(out, name)
		}
	}
	return out, rows.Err()
}
func (exasolDialect) objects(ctx context.Context, q queryer, schema string) (*sql.Rows, error) {
	return q.QueryContext(ctx, "SELECT TABLE_NAME, 'TABLE' AS TABLE_TYPE FROM EXA_ALL_TABLES WHERE TABLE_SCHEMA=? ORDER BY TABLE_NAME", schema)
}
func (exasolDialect) structure(ctx context.Context, _ *Session, q queryer, o contract.ObjectRef) (contract.Table, error) {
	t := contract.Table{Object: o}
	rows, err := q.QueryContext(ctx, "SELECT COLUMN_NAME, COLUMN_TYPE, COLUMN_IS_NULLABLE, COLUMN_IDENTITY FROM EXA_ALL_COLUMNS WHERE COLUMN_SCHEMA=? AND COLUMN_TABLE=? ORDER BY COLUMN_ORDINAL_POSITION", o.Schema, o.Name)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, typ string
		var nullable, identity sql.NullString
		if err := rows.Scan(&name, &typ, &nullable, &identity); err != nil {
			return t, err
		}
		f := contract.Field{Name: name, DatabaseType: typ, Nullable: strings.EqualFold(nullable.String, "TRUE") || strings.EqualFold(nullable.String, "YES"), Primary: identity.Valid && (identity.String == "1" || strings.EqualFold(identity.String, "TRUE"))}
		t.Columns = append(t.Columns, f)
		if f.Primary {
			t.Key = append(t.Key, f.Name)
		}
	}
	t.Editable = len(t.Key) > 0
	if len(t.Columns) == 0 {
		return t, errors.New("Exasol object absent")
	}
	return t, rows.Err()
}

var _ dialectStrategy = exasolDialect{}
