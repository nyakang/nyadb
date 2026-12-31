package dremio

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/jdbcplugin"
)

func (s *Session) DataReads() contract.DataReads {
	return contract.DataReads{AdvancedLoader: s.page, Count: s.count, TableMetadata: s.dataMetadata, TableInfo: s.tableInfo}
}

func (s *Session) DataFilterModes() []string {
	return []string{"equal", "not_equal", "less", "greater", "is_null", "is_not_null"}
}

func (s *Session) dataMetadata(ctx context.Context, id int64, schema, name string) (*contract.TableStructure, error) {
	if id != s.id || !validSchema(schema) {
		return nil, connections.ErrInvalid
	}
	return s.structure(ctx, s.Namespace(schema).Object("", name))
}

func (s *Session) tableInfo(ctx context.Context, id int64, schema, name string) (*contract.TableInfo, error) {
	t, err := s.dataMetadata(ctx, id, schema, name)
	if err != nil {
		return nil, err
	}
	return &contract.TableInfo{Database: schema, Name: name, Engine: t.Engine, Kind: t.Kind}, nil
}

func (s *Session) count(ctx context.Context, id int64, schema, name string) (int64, error) {
	if _, err := s.dataMetadata(ctx, id, schema, name); err != nil {
		return 0, err
	}
	set, err := s.generated(ctx, "SELECT COUNT(*) FROM "+quote(schema)+"."+quote(name))
	if err != nil {
		return 0, err
	}
	if len(set.Columns) != 1 || len(set.Rows) != 1 || set.Rows[0][0].Kind != contract.Integer {
		return 0, jdbcplugin.ErrProtocol
	}
	n, err := strconv.ParseInt(set.Rows[0][0].Text, 10, 64)
	if err != nil || n < 0 {
		return 0, jdbcplugin.ErrProtocol
	}
	return n, nil
}

func gridKind(typ string) contract.CellKind {
	switch typ {
	case "INTEGER", "BIGINT", "SMALLINT", "TINYINT":
		return contract.Integer
	case "CHARACTER VARYING", "CHARACTER", "VARCHAR":
		return contract.Text
	case "BOOLEAN":
		return contract.Boolean
	case "DOUBLE", "DOUBLE PRECISION", "REAL", "FLOAT":
		return contract.Floating
	case "DECIMAL", "NUMERIC":
		return contract.Decimal
	case "DATE", "TIME", "TIMESTAMP":
		return contract.DateTime
	}
	return ""
}

func (s *Session) page(ctx context.Context, id int64, schema, name string, opt contract.DataOptions) (*contract.DataPage, error) {
	started := time.Now()
	if opt.Offset < 0 || opt.Offset > 1<<50 || opt.Limit < 1 || opt.Limit > contract.DataMaxPageSize {
		return nil, contract.ErrDataPage
	}
	if opt.After != nil || opt.UseKeyset {
		return nil, contract.ErrUnsupported
	}
	if o := opt.Object; o != (contract.ObjectRef{}) && (o.Namespace() != s.Namespace(schema) || o.Name != name) {
		return nil, connections.ErrInvalid
	}
	t, err := s.dataMetadata(ctx, id, schema, name)
	if err != nil {
		return nil, err
	}
	if opt.Object != (contract.ObjectRef{}) && opt.Object != t.Object {
		return nil, connections.ErrInvalid
	}
	if len(t.Columns) > 512 {
		return nil, contract.ErrDataPage
	}
	dialect := agentbridge.GridDialect{Ident: quote, Kind: gridKind,
		Preview: func(expr string) string { return "SUBSTRING(src." + expr + ",1,1025) AS " + expr },
		Paginate: func(body string, offset int64, limit int) string {
			return fmt.Sprintf("SELECT %s LIMIT %d OFFSET %d", body, limit, offset)
		},
		Query: func(ctx context.Context, sql string, limit int) (contract.ResultSet, error) {
			set, err := s.generated(ctx, sql)
			if err != nil {
				return contract.ResultSet{}, err
			}
			if len(set.Columns) != len(t.Columns) || len(set.Rows) > limit {
				return contract.ResultSet{}, jdbcplugin.ErrProtocol
			}
			// Only the catalog can disambiguate the JDBC plugin's JSON scalars.
			for _, row := range set.Rows {
				for i, c := range row {
					kind := gridKind(t.Columns[i].DataType)
					if (kind == contract.Floating || kind == contract.Decimal) && (c.Kind == contract.Integer || c.Kind == contract.Decimal) || kind == contract.DateTime && c.Kind == contract.Text {
						row[i].Kind = kind
					}
				}
			}
			return *set, nil
		}}
	return dialect.LoadGrid(ctx, t, opt, started)
}
