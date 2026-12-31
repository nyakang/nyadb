package kylin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// DBX list_schemas is empty and list_databases reports defaultCatalog.
// Use the same v4 metadata endpoint as Kylin JDBC to preserve each table's
// schema, including names containing JDBC pattern characters.
type table struct {
	Schema  string `json:"table_SCHEM"`
	Name    string `json:"table_NAME"`
	Type    string `json:"table_TYPE"`
	Comment string `json:"remarks"`
	Columns []struct {
		Schema   string `json:"table_SCHEM"`
		Table    string `json:"table_NAME"`
		Name     string `json:"column_NAME"`
		Type     string `json:"type_NAME"`
		Position int64  `json:"ordinal_POSITION"`
		Nullable string `json:"is_NULLABLE"`
		Length   *int64 `json:"column_SIZE"`
		Scale    *int64 `json:"decimal_DIGITS"`
		Comment  string `json:"remarks"`
	} `json:"columns"`
}

func (s *Session) initCatalog(c connections.Profile, password string) error {
	target := url.URL{Scheme: "http", Host: net.JoinHostPort(c.Host, strconv.Itoa(int(c.Port))), Path: "/kylin/api/query/tables_and_columns", RawQuery: url.Values{"project": {s.project}}.Encode()}
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		cancel()
		return connections.ErrInvalid
	}
	req.SetBasicAuth(c.Username, password)
	req.Header.Set("Accept", "application/vnd.apache.kylin-v4-public+json")
	s.client = &http.Client{
		Transport:     &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second},
		Timeout:       time.Duration(c.KylinOptions.ConnectTimeoutSeconds) * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	s.request.Store(req)
	s.cancel = cancel
	return nil
}

func (s *Session) tables(ctx context.Context) ([]table, error) {
	req := s.request.Load()
	if req == nil || !s.Alive() {
		return nil, contract.ErrRevoked
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(req.Context(), cancel)
	defer stop()
	resp, err := s.client.Do(req.Clone(child))
	if err != nil {
		if child.Err() != nil {
			return nil, child.Err()
		}
		return nil, errors.New("Kylin project metadata request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Kylin project metadata HTTP %d", resp.StatusCode)
	}
	const max = 16 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil || len(data) > max {
		return nil, agentbridge.ErrProtocol
	}
	var result struct {
		Code string
		Data []table
	}
	if json.Unmarshal(data, &result) != nil || result.Code != "000" || result.Data == nil {
		return nil, agentbridge.ErrProtocol
	}
	seen := map[[2]string]bool{}
	for _, t := range result.Data {
		key := [2]string{t.Schema, t.Name}
		if !sqltext.ValidName(t.Name) || !sqltext.ValidName(t.Schema) || seen[key] {
			return nil, agentbridge.ErrProtocol
		}
		if t.Type != "TABLE" {
			return nil, contract.ErrUnsupported
		}
		seen[key] = true
	}
	if !s.Alive() {
		return nil, contract.ErrRevoked
	}
	return result.Data, nil
}

func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	tables, err := s.tables(ctx)
	if err != nil {
		return nil, err
	}
	var out []contract.Namespace
	seen := map[string]bool{}
	for _, t := range tables {
		if !seen[t.Schema] {
			seen[t.Schema] = true
			out = append(out, contract.Namespace{Ref: s.Namespace(t.Schema), Label: t.Schema})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out, nil
}

func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if n != s.Namespace(n.Schema) || !sqltext.ValidName(n.Schema) {
		return nil, connections.ErrInvalid
	}
	tables, err := s.tables(ctx)
	if err != nil {
		return nil, err
	}
	var out []contract.DBObject
	for _, t := range tables {
		if t.Schema == n.Schema {
			out = append(out, contract.DBObject{Ref: n.Object("table", t.Name), Name: t.Name, Kind: "表", Engine: "Apache Kylin", Comment: t.Comment})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if o.Namespace() != s.Namespace(o.Schema) || !sqltext.ValidName(o.Schema) || !sqltext.ValidName(o.Name) {
		return nil, connections.ErrInvalid
	}
	if o.Kind != "table" {
		return nil, contract.ErrUnsupported
	}
	tables, err := s.tables(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range tables {
		if t.Schema != o.Schema || t.Name != o.Name {
			continue
		}
		if len(t.Columns) == 0 {
			return nil, agentbridge.ErrProtocol
		}
		result := &contract.TableStructure{Object: o, Name: t.Name, Database: t.Schema, Engine: "Apache Kylin", Kind: "表"}
		seen := map[string]bool{}
		for i, c := range t.Columns {
			if c.Schema != t.Schema || c.Table != t.Name || seen[c.Name] || !sqltext.ValidName(c.Name) || c.Type == "" || c.Position != int64(i+1) || c.Nullable != "YES" && c.Nullable != "NO" {
				return nil, agentbridge.ErrProtocol
			}
			seen[c.Name] = true
			column := contract.StructureColumn{Name: c.Name, Type: c.Type, DataType: c.Type, Position: c.Position, Nullable: c.Nullable == "YES", Comment: c.Comment}
			// A Kylin lookup model's PK tag is not a physical uniqueness guarantee.
			if c.Length != nil && *c.Length > 0 {
				switch gridKind(c.Type) {
				case contract.Text:
					column.CharacterMaxLength = c.Length
				case contract.Decimal:
					column.NumericPrecision, column.NumericScale = c.Length, c.Scale
				}
			}
			result.Columns = append(result.Columns, column)
		}
		return result, nil
	}
	return nil, connections.ErrNotFound
}

var _ contract.MetadataProvider = (*Session)(nil)
