// Package phoenix supports single-node ZooKeeper and Query Server JDBC endpoints.
package phoenix

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/jdbcplugin"
	"github.com/nyakang/nyadb/internal/services/jdbcsession"
)

type Provider struct{ Store *driverstore.Store }
type Session struct{ *jdbcsession.Session }

const defaultLabel = "(default)"

func (p Provider) Open(ctx context.Context, profile connections.Profile, password string) (contract.Session, error) {
	v, err := connections.NormalizeProfile(profile)
	a := v.PhoenixOptions
	if err != nil || v.Kind != connections.Phoenix || password != "" || a.DriverVersion == "" {
		return nil, connections.ErrInvalid
	}
	host := fmt.Sprintf("%s:%d", v.Host, v.Port)
	url := "jdbc:phoenix:" + host + ":/hbase"
	if a.Mode == connections.PhoenixQueryServer {
		url = "jdbc:phoenix:thin:url=http://" + host + ";serialization=PROTOBUF"
	}
	base, err := jdbcsession.Open(ctx, p.Store, jdbcsession.Options{
		ProfileID: v.ID, Kind: v.Kind, DriverVersion: a.DriverVersion, DriverSHA256: a.DriverSHA256,
		DriverDirectory: a.DriverDirectory, DriverClass: a.DriverClass(),
		ConnectTimeoutSeconds: a.ConnectTimeoutSeconds, QueryTimeoutSeconds: a.QueryTimeoutSeconds,
		ValidSchema: validName, DefaultSchemaLabel: defaultLabel,
	}, url, "", "")
	if err != nil {
		return nil, err
	}
	return &Session{base}, nil
}

func validName(s string) bool { return utf8.ValidString(s) && sqltext.ValidName(s) }
func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
func schemaPredicate(s string) string {
	if s == "" {
		return "TABLE_SCHEM IS NULL"
	}
	return "TABLE_SCHEM=" + literal(s)
}

func (s *Session) Namespace(label string) contract.NamespaceRef {
	if label == defaultLabel {
		label = ""
	}
	return contract.NamespaceRef{ProfileID: s.ProfileID(), Schema: label}
}

// Phoenix JDBC listSchemas omits default-schema tables. Use the catalog header
// rows, excluding tenant-specific objects, indexes and column-family records.
const headers = " FROM SYSTEM.CATALOG WHERE TENANT_ID IS NULL AND COLUMN_NAME IS NULL AND COLUMN_FAMILY IS NULL AND TABLE_TYPE IN ('s','u','v')"

func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	set, err := s.Read(ctx, "SELECT DISTINCT TABLE_SCHEM"+headers+" ORDER BY TABLE_SCHEM")
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 1 {
		return nil, jdbcplugin.ErrProtocol
	}
	var out []contract.Namespace
	seen := map[string]bool{}
	for _, row := range set.Rows {
		label := row[0].Text
		if row[0].Kind == contract.Null {
			label = defaultLabel
		} else if row[0].Kind != contract.Text || !validName(label) || label == defaultLabel {
			return nil, jdbcplugin.ErrProtocol
		}
		if seen[label] {
			return nil, jdbcplugin.ErrProtocol
		}
		seen[label] = true
		out = append(out, contract.Namespace{Ref: s.Namespace(label), Label: label})
	}
	return out, nil
}

func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if n != s.Namespace(n.Schema) || n.Schema != "" && !validName(n.Schema) {
		return nil, connections.ErrInvalid
	}
	set, err := s.Read(ctx, "SELECT TABLE_SCHEM,TABLE_NAME,TABLE_TYPE"+headers+" AND "+schemaPredicate(n.Schema)+" ORDER BY TABLE_NAME")
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 3 {
		return nil, jdbcplugin.ErrProtocol
	}
	var out []contract.DBObject
	seen := map[string]bool{}
	for _, row := range set.Rows {
		name := row[1].Text
		if row[0].Text != n.Schema || (row[0].Kind == contract.Null) != (n.Schema == "") || !validName(name) || row[1].Kind != contract.Text || seen[name] {
			return nil, jdbcplugin.ErrProtocol
		}
		seen[name] = true
		kind, label := "table", "表"
		switch row[2].Text {
		case "u", "s":
		case "v":
			kind, label = "view", "视图"
		default:
			return nil, jdbcplugin.ErrProtocol
		}
		out = append(out, contract.DBObject{Ref: n.Object(kind, name), Kind: label, Name: name, Engine: "Apache Phoenix"})
	}
	return out, nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if o.Kind != "table" && o.Kind != "view" {
		return nil, connections.ErrInvalid
	}
	return s.structure(ctx, o)
}

func (s *Session) structure(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if !validName(o.Name) {
		return nil, connections.ErrInvalid
	}
	objects, err := s.Browse(ctx, o.Namespace())
	if err != nil {
		return nil, err
	}
	t := &contract.TableStructure{Object: o, Database: o.Schema, Name: o.Name, Engine: "Apache Phoenix"}
	for _, obj := range objects {
		if obj.Ref == o || o.Kind == "" && obj.Name == o.Name {
			t.Object = obj.Ref
			t.Kind = obj.Kind
			break
		}
	}
	if o.Schema == "" {
		t.Database = defaultLabel
	}
	if t.Kind == "" {
		return nil, connections.ErrNotFound
	}
	raw, err := s.Metadata(ctx, "getColumns", map[string]any{"database": "", "schema": o.Schema, "table": o.Name})
	if err != nil {
		return nil, err
	}
	var columns []struct {
		Name      string
		Type      string  `json:"data_type"`
		Nullable  *bool   `json:"is_nullable"`
		Default   *string `json:"column_default"`
		Precision *int64  `json:"numeric_precision"`
		Scale     *int64  `json:"numeric_scale"`
		Length    *int64  `json:"character_maximum_length"`
	}
	if json.Unmarshal(raw, &columns) != nil || len(columns) == 0 {
		return nil, jdbcplugin.ErrProtocol
	}
	// Thin JDBC reports is_primary_key=false even on single-column primary
	// keys. Match all columns by ordinal and name before using server key data.
	set, err := s.Read(ctx, "SELECT COLUMN_NAME,KEY_SEQ,ORDINAL_POSITION FROM SYSTEM.CATALOG WHERE TENANT_ID IS NULL AND COLUMN_NAME IS NOT NULL AND "+schemaPredicate(o.Schema)+" AND TABLE_NAME="+literal(o.Name)+" ORDER BY ORDINAL_POSITION")
	if err != nil {
		return nil, err
	}
	if len(set.Columns) != 3 || len(set.Rows) != len(columns) {
		return nil, jdbcplugin.ErrProtocol
	}
	seen := map[string]bool{}
	for i, c := range columns {
		row := set.Rows[i]
		if !validName(c.Name) || seen[c.Name] || c.Type == "" || c.Nullable == nil || row[0].Text != c.Name || row[2].Text != strconv.Itoa(i+1) {
			return nil, jdbcplugin.ErrProtocol
		}
		seen[c.Name] = true
		col := contract.StructureColumn{Name: c.Name, Type: c.Type, DataType: c.Type, Position: int64(i + 1), Nullable: *c.Nullable, Default: c.Default, NumericPrecision: c.Precision, NumericScale: c.Scale, CharacterMaxLength: c.Length}
		if row[1].Kind != contract.Null {
			n, e := strconv.Atoi(row[1].Text)
			if e != nil || n < 1 || n > len(columns) {
				return nil, jdbcplugin.ErrProtocol
			}
			col.Key = "PRI"
		}
		t.Columns = append(t.Columns, col)
	}
	return t, nil
}

var _ contract.MetadataProvider = (*Session)(nil)

func (s *Session) DataReads() contract.DataReads {
	return jdbcsession.Grid{Session: s.Session, Namespace: s.Namespace, Lookup: s.dataMetadata, Substring: "SUBSTR", AllowUnqualified: true}.DataReads()
}

func (s *Session) dataMetadata(ctx context.Context, id int64, schema, name string) (*contract.TableStructure, error) {
	if id != s.ProfileID() {
		return nil, connections.ErrInvalid
	}
	return s.structure(ctx, s.Namespace(schema).Object("", name))
}
