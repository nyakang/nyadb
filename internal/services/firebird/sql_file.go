package firebird

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

var ErrSQLFileRead = errors.New("Firebird SQL 文件读取失败；尚未执行任何语句")

// ExecuteFile reads one bounded original file before dispatch, then uses the
// document's existing physical lease and Firebird statement splitter. SET TERM
// remains a client directive. Statements retain normal explicit transactions;
// a file is never implicitly wrapped in a transaction or replayed.
func (q *queryLease) ExecuteFile(ctx context.Context, database string, reader io.Reader) (contract.SQLResult, error) {
	if ctx == nil || reader == nil || database != "" && database != q.owner.config.Database {
		return contract.SQLResult{}, connections.ErrInvalid
	}
	if err := q.CheckQueryLease(); err != nil {
		return contract.SQLResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return contract.SQLResult{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(reader, sqltext.FirebirdMaxSourceBytes+1))
	if err != nil {
		return contract.SQLResult{}, ErrSQLFileRead
	}
	if len(raw) > sqltext.FirebirdMaxSourceBytes {
		return contract.SQLResult{}, agentbridge.ErrLimit
	}
	return q.Execute(ctx, database, strings.TrimPrefix(string(raw), "\uFEFF"))
}

var _ contract.QueryFileLease = (*queryLease)(nil)
