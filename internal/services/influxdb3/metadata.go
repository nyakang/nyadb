package influxdb3

import (
	"context"
	"encoding/json"
	"strings"
)

func textField(row Row, name string) (string, bool) {
	raw, ok := row.Get(name)
	if !ok {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}
func (c *Client) Databases(ctx context.Context) ([]string, Receipt, error) {
	r, e := c.read(ctx, "GET", "/api/v3/configure/database?format=json", nil)
	if e != nil {
		return nil, r, e
	}
	rows, e := decodeRows(r.Body)
	if e != nil {
		return nil, r, e
	}
	names := []string{}
	seen := map[string]bool{}
	for _, row := range rows {
		name := ""
		found := false
		for _, key := range []string{"iox::database", "db_name", "name"} {
			if _, ok := row.Get(key); !ok {
				continue
			}
			value, ok := textField(row, key)
			if !ok || !validIdentity(value) || found && value != name {
				return nil, r, ErrProtocol
			}
			name, found = value, true
		}
		if !found || seen[name] {
			return nil, r, ErrProtocol
		}
		seen[name] = true
		names = append(names, name)
	}
	return names, r, nil
}

type Table struct{ Database, Catalog, Schema, Name, Type string }

func (c *Client) Tables(ctx context.Context, database string) ([]Table, Receipt, error) {
	rows, r, e := c.Query(ctx, database, "SHOW TABLES")
	if e != nil {
		return nil, r, e
	}
	tables := []Table{}
	seen := map[string]bool{}
	for _, row := range rows {
		schema, ok := textField(row, "table_schema")
		if !ok || !validIdentity(schema) {
			return nil, r, ErrProtocol
		}
		if schema != "iox" {
			continue
		}
		name, nok := textField(row, "table_name")
		catalog, cok := textField(row, "table_catalog")
		kind, kok := textField(row, "table_type")
		if !nok || !cok || !kok || !validIdentity(name) || !validIdentity(catalog) || kind == "" || seen[name] {
			return nil, r, ErrProtocol
		}
		seen[name] = true
		tables = append(tables, Table{Database: database, Catalog: catalog, Schema: schema, Name: name, Type: kind})
	}
	return tables, r, nil
}

// Column contains native metadata only. In particular, a time column is not
// inferred to be a primary key: several tag sets can share one timestamp.
type Column struct {
	Name, DataType string
	Nullable       bool
}

func (c *Client) Columns(ctx context.Context, database, table string) ([]Column, Receipt, error) {
	if !validIdentity(table) {
		return nil, Receipt{}, ErrInvalid
	}
	sql := "SELECT column_name, data_type, is_nullable FROM information_schema.columns WHERE table_name = '" + strings.ReplaceAll(table, "'", "''") + "' AND table_schema = 'iox' ORDER BY ordinal_position"
	rows, r, e := c.Query(ctx, database, sql)
	if e != nil {
		return nil, r, e
	}
	columns := []Column{}
	seen := map[string]bool{}
	for _, row := range rows {
		name, nok := textField(row, "column_name")
		kind, kok := textField(row, "data_type")
		nullable, ok := textField(row, "is_nullable")
		if !nok || !kok || !ok || !validIdentity(name) || kind == "" || !validText(kind) || seen[name] || nullable != "YES" && nullable != "NO" {
			return nil, r, ErrProtocol
		}
		seen[name] = true
		columns = append(columns, Column{Name: name, DataType: kind, Nullable: nullable == "YES"})
	}
	return columns, r, nil
}
