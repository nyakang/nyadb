// Package nebula owns the native NebulaGraph graphd client and exposes its
// bounded nGQL results through the neutral workbench contracts.
package nebula

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	nebula "github.com/vesoft-inc/nebula-go/v3"
)

var (
	ErrInvalid = errors.New("invalid NebulaGraph request")
	ErrClosed  = errors.New("NebulaGraph session is closed")
)

type Session struct {
	mu        sync.Mutex
	profileID int64
	profile   connections.Profile
	pool      *nebula.ConnectionPool
	conn      *nebula.Session
	closed    bool
	execMu    sync.Mutex
}

func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	p, err := connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.NebulaGraph || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conf := nebula.GetDefaultConf()
	conf.MaxConnPoolSize, conf.MinConnPoolSize = 2, 1
	conf.TimeOut = 15 * time.Second
	addresses := []nebula.HostAddress{{Host: p.Host, Port: int(p.Port)}}
	var pool *nebula.ConnectionPool
	if p.TLSMode == "disable" {
		pool, err = nebula.NewConnectionPool(addresses, conf, nil)
	} else {
		tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: p.Host, InsecureSkipVerify: p.TLSMode == "require"} // #nosec G402
		pool, err = nebula.NewSslConnectionPool(addresses, conf, tlsConfig, nil)
	}
	if err != nil {
		return nil, err
	}
	conn, err := pool.GetSession(p.Username, password)
	if err != nil {
		pool.Close()
		return nil, err
	}
	if err = conn.Ping(); err != nil {
		conn.Release()
		pool.Close()
		return nil, err
	}
	return &Session{profileID: p.ID, profile: p, pool: pool, conn: conn}, nil
}

func (s *Session) ProfileID() int64   { return s.profileID }
func (s *Session) Generation() uint64 { return 1 }
func (s *Session) Capabilities() contract.Capabilities {
	return contract.Capabilities{Query: true, Metadata: true, Objects: true, Documents: true, Export: true, JSONL: true}
}
func (s *Session) Catalog() string { return s.profile.Database }

func (s *Session) current() (*nebula.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.conn == nil {
		return nil, ErrClosed
	}
	return s.conn, nil
}

func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	conn, pool := s.conn, s.pool
	s.conn, s.pool = nil, nil
	s.mu.Unlock()
	if conn != nil {
		conn.Release()
	}
	if pool != nil {
		pool.Close()
	}
	return nil
}

func (s *Session) ReserveQuery(uint64) (contract.QueryLease, error) {
	if _, err := s.current(); err != nil {
		return nil, contract.ErrRevoked
	}
	return &queryLease{s: s}, nil
}

type queryLease struct {
	s        *Session
	mu       sync.Mutex
	released bool
}

func (q *queryLease) Preconnect(context.Context) error {
	_, err := q.s.current()
	return err
}
func (q *queryLease) Replace() (contract.QueryLease, error) {
	return q.s.ReserveQuery(uint64(q.s.profileID))
}
func (q *queryLease) Release() { q.mu.Lock(); q.released = true; q.mu.Unlock() }
func (q *queryLease) CheckQueryLease() error {
	q.mu.Lock()
	released := q.released
	q.mu.Unlock()
	if released {
		return contract.ErrRevoked
	}
	_, err := q.s.current()
	return err
}
func (q *queryLease) Execute(ctx context.Context, database, source string) (contract.SQLResult, error) {
	if err := q.CheckQueryLease(); err != nil {
		return contract.SQLResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return contract.SQLResult{}, err
	}
	conn, err := q.s.current()
	if err != nil {
		return contract.SQLResult{}, err
	}
	q.s.execMu.Lock()
	defer q.s.execMu.Unlock()
	if database == "" {
		database = q.s.profile.Database
	}
	if database != "" {
		if _, err = executeChecked(conn, "USE "+quoteIdentifier(database)); err != nil {
			return contract.SQLResult{}, err
		}
	}
	result, err := executeChecked(conn, source)
	if err != nil {
		return contract.SQLResult{}, err
	}
	return sqlResult(result), nil
}

func (q *queryLease) ExecuteGraph(ctx context.Context, request contract.GraphQueryRequest) (contract.GraphResult, error) {
	if err := q.CheckQueryLease(); err != nil {
		return contract.GraphResult{}, err
	}
	if len(request.Parameters) != 0 {
		return contract.GraphResult{}, ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return contract.GraphResult{}, err
	}
	conn, err := q.s.current()
	if err != nil {
		return contract.GraphResult{}, err
	}
	q.s.execMu.Lock()
	defer q.s.execMu.Unlock()
	database := request.Database
	if database == "" {
		database = q.s.profile.Database
	}
	if database != "" {
		if _, err = executeChecked(conn, "USE "+quoteIdentifier(database)); err != nil {
			return contract.GraphResult{}, err
		}
	}
	result, err := executeChecked(conn, request.Query)
	if err != nil {
		return contract.GraphResult{}, err
	}
	graph := contract.GraphResult{Columns: result.GetColNames(), Attempted: true, Completed: true, Summary: contract.GraphSummary{Database: database, QueryType: "nGQL"}}
	for i := range result.GetRows() {
		record, recordErr := result.GetRowValuesByIndex(i)
		if recordErr != nil {
			return contract.GraphResult{}, recordErr
		}
		row := make([]contract.GraphValue, len(graph.Columns))
		for j := range graph.Columns {
			value, valueErr := record.GetValueByIndex(j)
			if valueErr != nil {
				return contract.GraphResult{}, valueErr
			}
			row[j] = graphValue(value)
		}
		graph.Rows = append(graph.Rows, row)
	}
	return graph, nil
}
func (q *queryLease) ExecuteStream(ctx context.Context, database, source string, sink func(int, []contract.Column, []contract.Cell) error) (contract.SQLResult, error) {
	r, err := q.Execute(ctx, database, source)
	if err != nil {
		return contract.SQLResult{}, err
	}
	for i, set := range r.Sets {
		for _, row := range set.Rows {
			if err := sink(i, set.Columns, row); err != nil {
				return r, err
			}
		}
	}
	return r, nil
}

func executeChecked(conn *nebula.Session, source string) (*nebula.ResultSet, error) {
	result, err := conn.Execute(strings.TrimSpace(source))
	if err != nil {
		return nil, err
	}
	if !result.IsSucceed() {
		return nil, fmt.Errorf("NebulaGraph query failed: %s", result.GetErrorMsg())
	}
	return result, nil
}
func quoteIdentifier(v string) string { return "`" + strings.ReplaceAll(v, "`", "``") + "`" }

func sqlResult(result *nebula.ResultSet) contract.SQLResult {
	columns := result.GetColNames()
	rows := make([][]contract.Cell, 0, len(result.GetRows()))
	for i := range result.GetRows() {
		record, err := result.GetRowValuesByIndex(i)
		if err != nil {
			continue
		}
		row := make([]contract.Cell, len(columns))
		for j := range columns {
			value, err := record.GetValueByIndex(j)
			if err != nil {
				continue
			}
			row[j] = cell(value)
		}
		rows = append(rows, row)
	}
	set := contract.ResultSet{Columns: make([]contract.Column, len(columns)), Rows: rows}
	for i, name := range columns {
		set.Columns[i] = contract.Column{Name: name, DatabaseType: "nebula", Nullable: true}
	}
	r := contract.SQLResult{Sets: []contract.ResultSet{set}, AffectedRows: int64(len(rows))}
	r.SetLegacyView()
	return r
}

func cell(v *nebula.ValueWrapper) contract.Cell {
	if v == nil || v.IsNull() {
		return contract.Cell{Kind: contract.Null}
	}
	if v.IsBool() {
		b, _ := v.AsBool()
		return contract.Cell{Kind: contract.Boolean, Text: strconv.FormatBool(b)}
	}
	if v.IsInt() {
		n, _ := v.AsInt()
		return contract.Cell{Kind: contract.Integer, Text: strconv.FormatInt(n, 10)}
	}
	if v.IsFloat() {
		n, _ := v.AsFloat()
		return contract.Cell{Kind: contract.Floating, Text: strconv.FormatFloat(n, 'g', -1, 64)}
	}
	if v.IsString() {
		text, _ := v.AsString()
		return contract.Cell{Kind: contract.Text, Text: text}
	}
	return contract.Cell{Kind: contract.JSON, Text: v.String()}
}

func graphValue(v *nebula.ValueWrapper) contract.GraphValue {
	if v == nil || v.IsNull() {
		return contract.GraphValue{Kind: "null"}
	}
	if v.IsVertex() {
		node, err := v.AsNode()
		if err != nil {
			return contract.GraphValue{Kind: "string", Text: v.String()}
		}
		return contract.GraphValue{Kind: "node", Node: graphNode(node)}
	}
	if v.IsEdge() {
		edge, err := v.AsRelationship()
		if err != nil {
			return contract.GraphValue{Kind: "string", Text: v.String()}
		}
		return contract.GraphValue{Kind: "relationship", Relationship: graphRelationship(edge)}
	}
	if v.IsPath() {
		path, err := v.AsPath()
		if err != nil {
			return contract.GraphValue{Kind: "string", Text: v.String()}
		}
		out := &contract.GraphPath{}
		for _, node := range path.GetNodes() {
			out.Nodes = append(out.Nodes, *graphNode(node))
		}
		for _, edge := range path.GetRelationships() {
			out.Relationships = append(out.Relationships, *graphRelationship(edge))
		}
		return contract.GraphValue{Kind: "path", Path: out}
	}
	if v.IsList() || v.IsSet() {
		var values []nebula.ValueWrapper
		var err error
		if v.IsList() {
			values, err = v.AsList()
		} else {
			values, err = v.AsDedupList()
		}
		if err != nil {
			return contract.GraphValue{Kind: "string", Text: v.String()}
		}
		out := contract.GraphValue{Kind: "list"}
		for i := range values {
			out.Values = append(out.Values, graphValue(&values[i]))
		}
		return out
	}
	if v.IsMap() {
		items, err := v.AsMap()
		if err != nil {
			return contract.GraphValue{Kind: "string", Text: v.String()}
		}
		out := contract.GraphValue{Kind: "map"}
		for name, value := range items {
			out.Properties = append(out.Properties, contract.GraphProperty{Name: name, Value: graphValue(&value)})
		}
		return out
	}
	return cellToGraph(cell(v))
}

func cellToGraph(c contract.Cell) contract.GraphValue {
	return contract.GraphValue{Kind: string(c.Kind), Text: c.Text}
}

func graphNode(node *nebula.Node) *contract.GraphNode {
	if node == nil {
		return nil
	}
	id := node.GetID().String()
	out := &contract.GraphNode{ElementID: id, Labels: node.GetTags()}
	for _, tag := range out.Labels {
		properties, err := node.Properties(tag)
		if err != nil {
			continue
		}
		for name, value := range properties {
			out.Properties = append(out.Properties, contract.GraphProperty{Name: name, Value: graphValue(value)})
		}
	}
	return out
}

func graphRelationship(edge *nebula.Relationship) *contract.GraphRelationship {
	if edge == nil {
		return nil
	}
	return &contract.GraphRelationship{ElementID: edge.GetEdgeName() + ":" + edge.GetSrcVertexID().String() + ":" + edge.GetDstVertexID().String(), StartElementID: edge.GetSrcVertexID().String(), EndElementID: edge.GetDstVertexID().String(), Type: edge.GetEdgeName()}
}

func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	q, err := s.ReserveQuery(uint64(s.profileID))
	if err != nil {
		return nil, err
	}
	defer q.Release()
	r, err := q.Execute(ctx, "", "SHOW SPACES")
	if err != nil {
		return nil, err
	}
	out := make([]contract.Namespace, 0, len(r.Rows))
	for _, row := range r.Sets[0].Rows {
		if len(row) > 0 && row[0].Text != "" {
			out = append(out, contract.Namespace{Ref: contract.NamespaceRef{ProfileID: s.profileID, Catalog: row[0].Text}, Label: row[0].Text})
		}
	}
	return out, nil
}

func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if n.ProfileID != s.profileID || n.Catalog == "" {
		return nil, connections.ErrInvalid
	}
	q, err := s.ReserveQuery(uint64(s.profileID))
	if err != nil {
		return nil, err
	}
	defer q.Release()
	var out []contract.DBObject
	for _, item := range []struct{ kind, sql string }{{"tag", "SHOW TAGS"}, {"edge", "SHOW EDGES"}} {
		r, e := q.Execute(ctx, n.Catalog, item.sql)
		if e != nil {
			return nil, e
		}
		for _, row := range r.Sets[0].Rows {
			if len(row) > 0 && row[0].Text != "" {
				out = append(out, contract.DBObject{Ref: contract.ObjectRef{ProfileID: s.profileID, Catalog: n.Catalog, Kind: item.kind, Name: row[0].Text}, Kind: item.kind, Name: row[0].Text})
			}
		}
	}
	return out, nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if o.ProfileID != s.profileID || o.Catalog == "" || o.Name == "" {
		return nil, connections.ErrInvalid
	}
	q, err := s.ReserveQuery(uint64(s.profileID))
	if err != nil {
		return nil, err
	}
	defer q.Release()
	r, err := q.Execute(ctx, o.Catalog, "DESCRIBE "+strings.ToUpper(o.Kind)+" "+quoteIdentifier(o.Name))
	if err != nil {
		return nil, err
	}
	t := &contract.TableStructure{Object: o}
	for _, row := range r.Sets[0].Rows {
		if len(row) >= 2 {
			t.Columns = append(t.Columns, contract.StructureColumn{Name: row[0].Text, DataType: row[1].Text, Type: row[1].Text, Nullable: true})
		}
	}
	return t, nil
}

var _ contract.Session = (*Session)(nil)
var _ contract.QueryProvider = (*Session)(nil)
var _ contract.MetadataProvider = (*Session)(nil)
var _ contract.GraphQueryLease = (*queryLease)(nil)
