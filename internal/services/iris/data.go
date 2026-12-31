package iris

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func (s *Session) DataReads() contract.DataReads {
	return contract.DataReads{AdvancedLoader: s.dataPage, Count: s.count, TableMetadata: s.dataMetadata, TableInfo: s.tableInfo}
}

func (s *Session) DataFilterModes() []string {
	return []string{"equal", "not_equal", "less", "greater", "is_null", "is_not_null"}
}

func (s *Session) dataMetadata(ctx context.Context, id int64, schema, name string) (*contract.TableStructure, error) {
	o, err := s.dataObject(ctx, id, schema, name, contract.ObjectRef{})
	if err != nil {
		return nil, err
	}
	return s.structure(ctx, o)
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
	if !safeName.MatchString(o.Schema) || !safeName.MatchString(o.Name) {
		return 0, contract.ErrUnsupported
	}
	set, err := s.dataQuery(ctx, "SELECT COUNT(*) FROM "+o.Schema+"."+o.Name, 1)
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
	switch strings.ToUpper(base) {
	case "BIT", "TINYINT", "INTEGER", "SMALLINT", "BIGINT":
		return contract.Integer
	case "DECIMAL", "NUMERIC":
		return contract.Decimal
	case "CHARACTER", "VARCHAR", "CHAR":
		return contract.Text
	case "DATE", "TIME", "TIMESTAMP":
		return contract.DateTime
	case "REAL", "DOUBLE":
		return contract.Floating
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
	t, err := s.columns(ctx, o)
	if err != nil {
		return nil, err
	}
	if len(t.Columns) > 512 {
		return nil, contract.ErrDataPage
	}
	if !safeName.MatchString(o.Schema) || !safeName.MatchString(o.Name) {
		return nil, contract.ErrUnsupported
	}
	for _, c := range t.Columns {
		if !safeName.MatchString(c.Name) {
			return nil, contract.ErrUnsupported
		}
	}
	dialect := agentbridge.GridDialect{
		Ident: func(name string) string { return name }, Kind: gridKind, Query: s.dataQuery, EditScope: s.editScope,
		Preview: func(expr string) string { return "SUBSTRING(src." + expr + ",1,1025) AS " + expr },
		Paginate: func(body string, offset int64, limit int) string {
			inner := fmt.Sprintf("SELECT TOP %d %s", offset+int64(limit), body)
			if offset == 0 {
				return inner
			}
			return fmt.Sprintf("SELECT * FROM (%s) WHERE %%VID > %d", inner, offset)
		},
	}
	page, err := dialect.LoadGrid(ctx, t, opt, start)
	if err == agentbridge.ErrRequest {
		return nil, connections.ErrInvalid
	}
	return page, err
}

// With delimited identifiers disabled, quoted column names can become
// constants. Generate only ordinary names from verified IRIS metadata.
var safeName = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_]*$")
