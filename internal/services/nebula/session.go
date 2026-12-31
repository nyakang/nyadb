// Package nebula owns the native NebulaGraph graphd client and exposes its
// bounded nGQL results through the neutral workbench contracts.
package nebula

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"slices"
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
	return contract.Capabilities{Query: true, Metadata: true, Objects: true, Export: true, JSONL: true}
}
func (s *Session) Catalog() string { return s.profile.Database }

func (s *Session) Namespace(space string) contract.NamespaceRef {
	if space == "" {
		space = s.profile.Database
	}
	return contract.NamespaceRef{ProfileID: s.profileID, Catalog: space}
}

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
	// Revoke queued work before waiting for the in-flight driver call.
	s.execMu.Lock()
	defer s.execMu.Unlock()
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

func (q *queryLease) Preconnect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return q.CheckQueryLease()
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

// USE and the statement share a graphd session. Check cancellation and
// lease ownership after queueing and again before dispatching the statement.
func (q *queryLease) execute(ctx context.Context, space, source string) (*nebula.ResultSet, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q.s.execMu.Lock()
	defer q.s.execMu.Unlock()
	if err := q.Preconnect(ctx); err != nil {
		return nil, err
	}
	conn, err := q.s.current()
	if err != nil {
		return nil, err
	}
	if space != "" {
		if _, err = executeChecked(conn, "USE "+quoteIdentifier(space)); err != nil {
			return nil, err
		}
		if err = q.Preconnect(ctx); err != nil {
			return nil, err
		}
	}
	return executeChecked(conn, source)
}

func (q *queryLease) Execute(ctx context.Context, database, source string) (contract.SQLResult, error) {
	result, err := q.execute(ctx, q.s.Namespace(database).Catalog, source)
	if err != nil {
		return contract.SQLResult{}, err
	}
	return sqlResult(result), nil
}

func (q *queryLease) ExecuteGraph(ctx context.Context, request contract.GraphQueryRequest) (contract.GraphResult, error) {
	if len(request.Parameters) != 0 {
		return contract.GraphResult{}, ErrInvalid
	}
	database := q.s.Namespace(request.Database).Catalog
	result, err := q.execute(ctx, database, request.Query)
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
	if sink == nil {
		return contract.SQLResult{}, ErrInvalid
	}
	r, err := q.Execute(ctx, database, source)
	if err != nil {
		return contract.SQLResult{}, err
	}
	for i, set := range r.Sets {
		for _, row := range set.Rows {
			if err := ctx.Err(); err != nil {
				return r, err
			}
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
	if v == nil || v.IsEmpty() || v.IsNull() {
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
	if v == nil || v.IsEmpty() || v.IsNull() {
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
		for _, name := range slices.Sorted(maps.Keys(items)) {
			value := items[name]
			out.Properties = append(out.Properties, contract.GraphProperty{Name: name, Value: graphValue(&value)})
		}
		return out
	}
	return cellToGraph(cell(v))
}

func cellToGraph(c contract.Cell) contract.GraphValue {
	kind := string(c.Kind)
	if c.Kind == contract.Text {
		kind = "string"
	} else if c.Kind == contract.Floating {
		kind = "float"
	}
	return contract.GraphValue{Kind: kind, Text: c.Text}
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
		for _, name := range slices.Sorted(maps.Keys(properties)) {
			value := properties[name]
			out.Properties = append(out.Properties, contract.GraphProperty{Name: name, Value: graphValue(value)})
		}
	}
	return out
}

func graphRelationship(edge *nebula.Relationship) *contract.GraphRelationship {
	if edge == nil {
		return nil
	}
	src, dst := edge.GetSrcVertexID().String(), edge.GetDstVertexID().String()
	out := &contract.GraphRelationship{ElementID: fmt.Sprintf("%q:%q:%q:%d", edge.GetEdgeName(), src, dst, edge.GetRanking()), StartElementID: src, EndElementID: dst, Type: edge.GetEdgeName()}
	values := edge.Properties()
	for _, name := range slices.Sorted(maps.Keys(values)) {
		out.Properties = append(out.Properties, contract.GraphProperty{Name: name, Value: graphValue(values[name])})
	}
	return out
}

func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	// Space discovery must work before the configured space exists.
	q := &queryLease{s: s}
	defer q.Release()
	result, err := q.execute(ctx, "", "SHOW SPACES")
	if err != nil {
		return nil, err
	}
	r := sqlResult(result)
	out := make([]contract.Namespace, 0, len(r.Rows))
	for _, row := range r.Sets[0].Rows {
		if len(row) > 0 && row[0].Text != "" {
			out = append(out, contract.Namespace{Ref: contract.NamespaceRef{ProfileID: s.profileID, Catalog: row[0].Text}, Label: row[0].Text})
		}
	}
	return out, nil
}

func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if n.ProfileID != s.profileID || n.Catalog == "" || n.Schema != "" {
		return nil, connections.ErrInvalid
	}
	q, err := s.ReserveQuery(uint64(s.profileID))
	if err != nil {
		return nil, err
	}
	defer q.Release()
	var out []contract.DBObject
	for _, item := range []struct{ kind, label, sql string }{{"tag", "图标签", "SHOW TAGS"}, {"edge", "关系类型", "SHOW EDGES"}} {
		r, e := q.Execute(ctx, n.Catalog, item.sql)
		if e != nil {
			return nil, e
		}
		for _, row := range r.Sets[0].Rows {
			if len(row) > 0 && row[0].Text != "" {
				out = append(out, contract.DBObject{Ref: contract.ObjectRef{ProfileID: s.profileID, Catalog: n.Catalog, Kind: item.kind, Name: row[0].Text}, Kind: item.label, Engine: "NebulaGraph", Name: row[0].Text})
			}
		}
	}
	return out, nil
}

func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if o.ProfileID != s.profileID || o.Catalog == "" || o.Name == "" || o.Schema != "" || (o.Kind != "tag" && o.Kind != "edge") {
		return nil, connections.ErrInvalid
	}
	q, err := s.ReserveQuery(uint64(s.profileID))
	if err != nil {
		return nil, err
	}
	defer q.Release()
	target := strings.ToUpper(o.Kind) + " " + quoteIdentifier(o.Name)
	r, err := q.Execute(ctx, o.Catalog, "DESCRIBE "+target)
	if err != nil {
		return nil, err
	}
	t := &contract.TableStructure{Object: o, Name: o.Name, Kind: o.Kind, Database: o.Catalog, Engine: "NebulaGraph"}
	for i, row := range r.Sets[0].Rows {
		if len(row) < 5 || (row[2].Text != "YES" && row[2].Text != "NO") {
			return nil, ErrInvalid
		}
		c := contract.StructureColumn{Position: int64(i + 1), Name: row[0].Text, Type: row[1].Text, DataType: row[1].Text, Nullable: row[2].Text == "YES", Comment: row[4].Text}
		if row[3].Kind != contract.Null {
			v := row[3].Text
			c.Default = &v
		}
		t.Columns = append(t.Columns, c)
	}
	ddl, err := q.Execute(ctx, o.Catalog, "SHOW CREATE "+target)
	if err != nil {
		return nil, err
	}
	rows := ddl.Sets[0].Rows
	if len(rows) != 1 || len(rows[0]) < 2 || rows[0][0].Text != o.Name || rows[0][1].Text == "" {
		return nil, ErrInvalid
	}
	t.Definition = rows[0][1].Text
	return t, nil
}

var _ contract.Session = (*Session)(nil)
var _ contract.QueryProvider = (*Session)(nil)
var _ contract.MetadataProvider = (*Session)(nil)
var _ contract.GraphQueryLease = (*queryLease)(nil)
