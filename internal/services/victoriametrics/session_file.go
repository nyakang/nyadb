package victoriametrics

import (
	"context"
	"github.com/nyakang/nyadb/internal/db/contract"
	"io"
	"unicode/utf8"
)

func (l *queryLease) ExecuteFile(ctx context.Context, namespace string, r io.Reader) (contract.SQLResult, error) {
	if ctx == nil || r == nil {
		return contract.SQLResult{}, ErrInvalid
	}
	if e := ctx.Err(); e != nil {
		return contract.SQLResult{}, e
	}
	raw, e := io.ReadAll(io.LimitReader(r, RequestLimit+1))
	if e != nil {
		return contract.SQLResult{}, e
	}
	if len(raw) > RequestLimit {
		return contract.SQLResult{}, ErrBounds
	}
	if !utf8.Valid(raw) {
		return contract.SQLResult{}, ErrInvalid
	}
	if e = ctx.Err(); e != nil {
		return contract.SQLResult{}, e
	}
	return l.Execute(ctx, namespace, string(raw))
}

var _ contract.QueryFileLease = (*queryLease)(nil)
