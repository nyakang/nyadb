package firebird

import (
	"context"
	"errors"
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
	return contract.DataReads{Loader: s.loadData, AdvancedLoader: s.dataPage, TableMetadata: s.dataMetadata, TableInfo: s.dataInfo, Count: s.dataCount, RowReader: s.readDataRow, Chunk: s.dataChunk}
}
func (s *Session) DataFilterModes() []string {
	return []string{"equal", "not_equal", "contains", "not_contains", "like", "not_like", "less", "greater", "is_null", "is_not_null"}
}

// Reads use workload admission, leaving metadata capacity available. Each
// operation owns one attachment and one read-only snapshot until terminal close.
func (s *Session) withRead(ctx context.Context, fn func(context.Context, *ManagedSession) error) (err error) {
	if s.config.Charset != "UTF8" || s.config.DataCharset != "" || s.config.SQLDialect != 3 {
		return contract.ErrUnsupported
	}
	original, receipts, err := s.process.openSession(ctx, false, true)
	for _, r := range receipts {
		s.observed("data-open", r)
	}
	if err != nil {
		return err
	}
	defer func() {
		r, e := original.Close()
		s.observed("data-close", r)
		err = errors.Join(err, managedFailure(e), ctx.Err())
	}()
	return fn(ctx, original)
}
func (s *Session) resolveData(ctx context.Context, original *ManagedSession, id int64, database, name string, ref contract.ObjectRef) (*contract.TableStructure, error) {
	if id != s.profileID || database != s.config.Database || !sqltext.ValidName(name) {
		return nil, connections.ErrInvalid
	}
	n := s.Namespace(database)
	if ref != (contract.ObjectRef{}) && (ref.Namespace() != n || ref.Name != name) {
		return nil, connections.ErrInvalid
	}
	if ref == (contract.ObjectRef{}) {
		rows, e := s.catalogRows(ctx, original, `SELECT RDB$VIEW_BLR IS NOT NULL AS IS_VIEW FROM RDB$RELATIONS WHERE RDB$RELATION_NAME=`+sqltext.Literal(name)+` AND COALESCE(RDB$SYSTEM_FLAG,0)=0`)
		if e != nil {
			return nil, e
		}
		if len(rows) != 1 {
			return nil, connections.ErrNotFound
		}
		kind := "table"
		if rows[0].text("IS_VIEW") == "true" {
			kind = "view"
		}
		ref = n.Object(kind, name)
	}
	return s.structure(ctx, original, ref)
}
func (s *Session) dataMetadata(ctx context.Context, id int64, database, name string) (out *contract.TableStructure, err error) {
	err = s.withMetadata(ctx, func(ctx context.Context, o *ManagedSession) error {
		out, err = s.resolveData(ctx, o, id, database, name, contract.ObjectRef{})
		return err
	})
	return
}
func (s *Session) dataInfo(ctx context.Context, id int64, database, name string) (*contract.TableInfo, error) {
	t, e := s.dataMetadata(ctx, id, database, name)
	if e != nil {
		return nil, e
	}
	return &contract.TableInfo{Database: database, Name: name, Kind: t.Kind, Engine: t.Engine, Comment: t.Comment}, nil
}
func (s *Session) loadData(ctx context.Context, id int64, database, name string, offset int64, limit int) (*contract.DataPage, error) {
	return s.dataPage(ctx, id, database, name, contract.DataOptions{Offset: offset, Limit: limit})
}
func (s *Session) dataPage(ctx context.Context, id int64, database, name string, o contract.DataOptions) (out *contract.DataPage, err error) {
	if o.Offset < 0 || o.Offset > 1<<50 || o.Limit < 1 || o.Limit > contract.DataMaxPageSize {
		return nil, contract.ErrDataPage
	}
	started := time.Now()
	err = s.withRead(ctx, func(ctx context.Context, original *ManagedSession) (err error) {
		t, err := s.resolveData(ctx, original, id, database, name, o.Object)
		if err != nil {
			return err
		}
		projection, err := dataProjection(t, 1024, false)
		if err != nil {
			return err
		}
		readToken, err := s.readTokenAvailable(ctx, original, t)
		if err != nil {
			return err
		}
		if readToken {
			projection += ",CAST(RDB$DB_KEY AS BLOB SUB_TYPE BINARY),RDB$RECORD_VERSION"
		}
		tail, err := dataWhereOrder(t, o, false)
		if err != nil {
			return err
		}
		template, err := dataWhereOrder(t, o, true)
		if err != nil {
			return err
		}
		selectSQL := "SELECT " + projection + " FROM " + quotedName(name)
		rows := fmt.Sprintf(" ROWS %d TO %d", o.Offset+1, o.Offset+int64(o.Limit)+1)
		cursor, page, err := original.original.OpenQueryCursor(ctx, agentbridge.QueryCursorOptions{SQL: selectSQL + tail + rows, PageSize: 1, MaxRows: o.Limit + 2, TimeoutSeconds: s.config.QueryTimeoutSeconds, Decoder: DecodeValue})
		s.observed("data-page", page.Receipt)
		if err != nil {
			return managedFailure(err)
		}
		defer func() { err = errors.Join(err, cursor.Close()) }()
		editable := t.Editable
		result := &contract.DataPage{Object: t.Object, Database: database, Table: name, ColumnMetadata: t.Columns, Editable: &editable, Offset: o.Offset, Limit: o.Limit, LiveRead: true, StableOrder: len(dataKeys(t)) > 0, QuerySQL: selectSQL + template + rows, FilterColumns: []string{}, SortColumns: []string{}}
		for _, c := range t.Columns {
			if c.ValueKind != "" && c.ValueKind != contract.Binary && c.ValueKind != contract.Floating {
				result.FilterColumns = append(result.FilterColumns, c.Name)
			}
			if c.ValueKind != "" && c.ValueKind != contract.Binary && !strings.HasPrefix(c.DataType, "BLOB") {
				result.SortColumns = append(result.SortColumns, c.Name)
			}
			result.Columns = append(result.Columns, c.Name)
			result.ColumnKinds = append(result.ColumnKinds, c.DataType)
		}
		budget := 16 << 20
		for {
			if len(page.SQL.Sets) != 1 || page.SQL.Truncated {
				return contract.ErrDataPage
			}
			for _, raw := range page.SQL.Sets[0].Rows {
				if len(result.Rows) == o.Limit {
					result.HasMore = true
					break
				}
				valueCount := len(t.Columns) * 3
				extra := 0
				if readToken {
					extra = 2
				}
				if len(raw) != valueCount+extra {
					return contract.ErrDataPage
				}
				cells, previews, fp, e := dataRows(t, raw[:valueCount], 1024, false)
				if e != nil {
					return e
				}
				for _, c := range cells {
					budget -= len(c.Text) + len(c.Bytes) + 128
				}
				if budget < 0 {
					return contract.ErrDataPage
				}
				result.Rows = append(result.Rows, previews)
				snap := s.dataSnapshot(t, cells, fp, "fingerprints")
				var ref *contract.RowRef
				if snap != nil {
					ref = &snap.Ref
				} else if readToken {
					snap, e = s.readSnapshot(t, fp, raw[valueCount], raw[valueCount+1])
					if e != nil {
						return e
					}
				}
				result.RowRefs = append(result.RowRefs, ref)
				result.RowSnapshots = append(result.RowSnapshots, snap)
			}
			if result.HasMore || !page.HasMore {
				break
			}
			page, err = cursor.Fetch(ctx, 1)
			s.observed("data-page", page.Receipt)
			if err != nil {
				return managedFailure(err)
			}
		}
		result.CompletedAt = time.Now()
		result.Duration = time.Since(started)
		out = result
		return nil
	})
	if err != nil {
		out = nil
	}
	return
}
func (s *Session) dataCount(ctx context.Context, id int64, database, name string) (out int64, err error) {
	err = s.withRead(ctx, func(ctx context.Context, original *ManagedSession) error {
		t, e := s.resolveData(ctx, original, id, database, name, contract.ObjectRef{})
		if e != nil {
			return e
		}
		rows, e := s.catalogRows(ctx, original, "SELECT COUNT(*) AS TOTAL FROM "+quotedName(t.Name))
		if e != nil {
			return e
		}
		if len(rows) != 1 {
			return contract.ErrUnsupported
		}
		out, e = rows[0].number("TOTAL")
		if out < 0 {
			return contract.ErrUnsupported
		}
		return e
	})
	return
}
func (s *Session) dataSnapshot(t *contract.TableStructure, cells []contract.Cell, fp []*string, mode string) *contract.RowSnapshot {
	keys := dataKeys(t)
	if len(keys) == 0 {
		return nil
	}

	snap := &contract.RowSnapshot{Mode: mode, Metadata: s.metadataDigest(t), Fingerprints: fp, Ref: contract.RowRef{Object: t.Object, Database: t.Database, Table: t.Name, Columns: keys}}
	for _, c := range t.Columns {
		snap.Columns = append(snap.Columns, c.Name)
	}
	for _, key := range keys {
		for i, c := range t.Columns {
			if c.Name == key {
				v := cells[i].Clone()
				if v.Kind == contract.Null || v.Truncated {
					return nil
				}
				snap.Ref.TypedValues = append(snap.Ref.TypedValues, v)
				data := []byte(v.Text)
				if v.Kind == contract.Binary {
					data = append([]byte(nil), v.Bytes...)
				}
				snap.Ref.Values = append(snap.Ref.Values, data)
			}
		}
	}
	if mode == "values" {
		for _, c := range cells {
			snap.Original = append(snap.Original, c.Clone())
		}
	}
	return snap
}

func dataLength(c contract.Cell) (int64, error) {
	if c.Kind != contract.Integer {
		return 0, contract.ErrUnsupported
	}
	n, e := strconv.ParseInt(c.Text, 10, 64)
	if e != nil || n < 0 {
		return 0, contract.ErrUnsupported
	}
	return n, nil
}

var _ contract.DataReadsProvider = (*Session)(nil)
