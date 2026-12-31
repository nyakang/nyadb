package kylin

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataReads() contract.DataReads {
	return contract.DataReads{AdvancedLoader: s.page, Count: s.count, TableMetadata: s.lookup, TableInfo: s.tableInfo}
}
func (s *Session) DataFilterModes() []string {
	return []string{"equal", "not_equal", "less", "greater", "is_null", "is_not_null"}
}

func (s *Session) lookup(ctx context.Context, id int64, schema, name string) (*contract.TableStructure, error) {
	if id != s.id {
		return nil, connections.ErrInvalid
	}
	return s.TableMetadata(ctx, s.Namespace(schema).Object("table", name))
}
func (s *Session) tableInfo(ctx context.Context, id int64, schema, name string) (*contract.TableInfo, error) {
	t, err := s.lookup(ctx, id, schema, name)
	if err != nil {
		return nil, err
	}
	return &contract.TableInfo{Database: schema, Name: name, Engine: t.Engine, Kind: t.Kind}, nil
}

func (s *Session) read(ctx context.Context, sql string, limit int) (contract.ResultSet, error) {
	var empty contract.ResultSet
	if !s.Alive() {
		return empty, contract.ErrRevoked
	}
	r, err := s.metadata.Call(ctx, "execute_query", map[string]any{"sql": sql, "maxRows": limit + 1, "timeoutSecs": s.timeout})
	if err != nil {
		return empty, err
	}
	if len(r.Result) > 8<<20 {
		return empty, contract.ErrDataPage
	}
	q, err := agentbridge.DecodeQuery(r, nil)
	if err != nil {
		return empty, err
	}
	if q.SQL.Truncated || len(q.SQL.Sets) != 1 || len(q.SQL.Sets[0].Rows) > limit {
		return empty, agentbridge.ErrProtocol
	}
	return q.SQL.Sets[0], nil
}

func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func (s *Session) count(ctx context.Context, id int64, schema, name string) (int64, error) {
	t, err := s.lookup(ctx, id, schema, name)
	if err != nil {
		return 0, err
	}
	set, err := s.read(ctx, "SELECT COUNT(*) FROM "+quote(t.Object.Schema)+"."+quote(t.Object.Name), 1)
	if err != nil {
		return 0, err
	}
	if len(set.Rows) != 1 || len(set.Columns) != 1 || set.Rows[0][0].Kind != contract.Integer {
		return 0, agentbridge.ErrProtocol
	}
	n, err := strconv.ParseInt(set.Rows[0][0].Text, 10, 64)
	if err != nil || n < 0 {
		return 0, agentbridge.ErrProtocol
	}
	return n, nil
}

func gridKind(typ string) contract.CellKind {
	base, _, _ := strings.Cut(typ, "(")
	switch strings.ToUpper(base) {
	case "INTEGER", "INT", "SMALLINT", "TINYINT", "BIGINT":
		return contract.Integer
	case "CHAR", "VARCHAR":
		return contract.Text
	case "DECIMAL", "NUMERIC":
		return contract.Decimal
	case "REAL", "DOUBLE", "FLOAT":
		return contract.Floating
	case "DATE", "TIMESTAMP", "TIME":
		return contract.DateTime
	case "BOOLEAN":
		return contract.Boolean
	}
	return ""
}

func (s *Session) page(ctx context.Context, id int64, schema, name string, opt contract.DataOptions) (*contract.DataPage, error) {
	started := time.Now()
	if opt.Offset < 0 || opt.Offset > 1<<31-1 || opt.Limit < 1 || opt.Limit > contract.DataMaxPageSize {
		return nil, contract.ErrDataPage
	}
	if opt.After != nil || opt.UseKeyset {
		return nil, contract.ErrUnsupported
	}
	if o := opt.Object; o != (contract.ObjectRef{}) && o != s.Namespace(schema).Object("table", name) {
		return nil, connections.ErrInvalid
	}
	t, err := s.lookup(ctx, id, schema, name)
	if err != nil {
		return nil, err
	}
	if len(t.Columns) > 512 {
		return nil, contract.ErrDataPage
	}
	dialect := agentbridge.GridDialect{
		Ident: quote, Kind: gridKind, Query: s.read,
		Preview: func(expr string) string { return "SUBSTRING(src." + expr + ",1,1025) AS " + expr },
		Paginate: func(body string, offset int64, limit int) string {
			return fmt.Sprintf("SELECT %s LIMIT %d OFFSET %d", body, limit, offset)
		},
	}
	return dialect.LoadGrid(ctx, t, opt, started)
}
