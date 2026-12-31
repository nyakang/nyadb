package db2

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataReads() contract.DataReads {
	return contract.DataReads{AdvancedLoader: s.dataPage, Count: s.count, TableMetadata: s.dataMetadata, TableInfo: s.tableInfo}
}

func (s *Session) DataFilterModes() []string {
	return []string{"equal", "not_equal", "less", "greater", "is_null", "is_not_null"}
}

func ident(v string) string                 { return `"` + strings.ReplaceAll(v, `"`, `""`) + `"` }
func literal(v string) string               { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }
func qualified(o contract.ObjectRef) string { return ident(o.Schema) + "." + ident(o.Name) }

// Grid SQL is generated internally. Execute one statement on the captured
// agent with no schema changes and no access to a SQL document's lease.
func (s *Session) dataQuery(ctx context.Context, text string, limit int) (contract.ResultSet, error) {
	var empty contract.ResultSet
	if !s.Alive() {
		return empty, contract.ErrRevoked
	}
	r, err := s.metadata.Call(ctx, "execute_query", map[string]any{"sql": text, "maxRows": limit + 1, "timeoutSecs": s.timeout})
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

func (s *Session) dataObject(ctx context.Context, id int64, schema, name string, original contract.ObjectRef) (contract.ObjectRef, error) {
	o := s.Namespace(schema).Object("table", name)
	if id != s.id || !sqltext.ValidName(schema) || !sqltext.ValidName(name) || original != (contract.ObjectRef{}) && (original.Namespace() != o.Namespace() || original.Name != name) {
		return o, connections.ErrInvalid
	}
	set, err := s.dataQuery(ctx, "SELECT TYPE FROM SYSCAT.TABLES WHERE TABSCHEMA="+literal(schema)+" AND TABNAME="+literal(name), 1)
	if err != nil {
		return o, err
	}
	if len(set.Rows) != 1 || len(set.Columns) != 1 {
		return o, connections.ErrNotFound
	}
	switch set.Rows[0][0].Text {
	case "T":
	case "V":
		o.Kind = "view"
	default:
		return o, contract.ErrUnsupported
	}
	if original != (contract.ObjectRef{}) && original != o {
		return o, connections.ErrInvalid
	}
	return o, nil
}

func (s *Session) dataMetadata(ctx context.Context, id int64, schema, name string) (*contract.TableStructure, error) {
	o, err := s.dataObject(ctx, id, schema, name, contract.ObjectRef{})
	if err != nil {
		return nil, err
	}
	return s.TableMetadata(ctx, o)
}

func (s *Session) tableInfo(ctx context.Context, id int64, schema, name string) (*contract.TableInfo, error) {
	t, err := s.dataMetadata(ctx, id, schema, name)
	if err != nil {
		return nil, err
	}
	return &contract.TableInfo{Database: schema, Name: name, Kind: t.Kind, Engine: t.Engine}, nil
}

func (s *Session) count(ctx context.Context, id int64, schema, name string) (int64, error) {
	o, err := s.dataObject(ctx, id, schema, name, contract.ObjectRef{})
	if err != nil {
		return 0, err
	}
	set, err := s.dataQuery(ctx, "SELECT BIGINT(COUNT_BIG(*)) FROM "+qualified(o), 1)
	if err != nil {
		return 0, err
	}
	if len(set.Columns) != 1 || len(set.Rows) != 1 || set.Rows[0][0].Kind != contract.Integer {
		return 0, agentbridge.ErrProtocol
	}
	return strconv.ParseInt(set.Rows[0][0].Text, 10, 64)
}

func gridKind(t string) contract.CellKind {
	base, _, _ := strings.Cut(t, "(")
	switch base {
	case "INTEGER", "SMALLINT", "BIGINT":
		return contract.Integer
	case "DECIMAL", "NUMERIC", "DECFLOAT":
		return contract.Decimal
	case "CHARACTER", "VARCHAR", "CHAR":
		return contract.Text
	case "DATE", "TIME", "TIMESTAMP":
		return contract.DateTime
	case "REAL", "DOUBLE":
		return contract.Floating
	case "BOOLEAN":
		return contract.Boolean
	}
	return ""
}

func (s *Session) dataPage(ctx context.Context, id int64, schema, name string, opt contract.DataOptions) (*contract.DataPage, error) {
	start := time.Now()
	if opt.Offset < 0 || opt.Offset > 1<<50 || opt.Limit < 1 || opt.Limit > contract.DataMaxPageSize {
		return nil, contract.ErrDataPage
	}
	if opt.After != nil || opt.UseKeyset {
		return nil, contract.ErrUnsupported
	}
	o, err := s.dataObject(ctx, id, schema, name, opt.Object)
	if err != nil {
		return nil, err
	}
	// Paging only needs columns. Avoid fetching DDL and trigger bodies on every read.
	t, err := s.tableColumns(ctx, o)
	if err != nil {
		return nil, err
	}
	if len(t.Columns) > 512 {
		return nil, contract.ErrDataPage
	}
	dialect := agentbridge.GridDialect{Ident: ident, Kind: gridKind, Query: s.dataQuery, EditScope: s.editScope,
		Preview: func(expr string) string { return "SUBSTRING(" + expr + ",1,1025,CODEUNITS32) AS " + expr },
		Paginate: func(body string, offset int64, limit int) string {
			return "SELECT " + body + fmt.Sprintf(" OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", offset, limit)
		},
	}
	page, err := dialect.LoadGrid(ctx, t, opt, start)
	if err == agentbridge.ErrRequest {
		return nil, connections.ErrInvalid
	}
	return page, err
}
