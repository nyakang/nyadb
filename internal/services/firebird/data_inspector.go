package firebird

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func dataKeyWhere(t *contract.TableStructure, ref contract.RowRef) (string, error) {
	keys := dataKeys(t)
	if ref.Object != t.Object || ref.Database != t.Database || ref.Table != t.Name || len(keys) == 0 || len(ref.Columns) != len(keys) || len(ref.TypedValues) != len(keys) || len(ref.Values) != len(keys) {
		return "", connections.ErrInvalid
	}
	var parts []string
	for i, key := range keys {
		value := ref.TypedValues[i]
		if ref.Columns[i] != key || value.Kind == contract.Null || value.Truncated {
			return "", connections.ErrInvalid
		}
		raw := []byte(value.Text)
		if value.Kind == contract.Binary {
			raw = value.Bytes
		}
		if len(raw) > contract.DataEditMaxBytes || !bytes.Equal(raw, ref.Values[i]) {
			return "", connections.ErrInvalid
		}
		for _, c := range t.Columns {
			if c.Name == key {
				if value.Kind != c.ValueKind {
					return "", connections.ErrInvalid
				}
				if value.Kind == contract.Boolean {
					raw = []byte(strings.ToUpper(value.Text))
				}
				expression, e := dataBytes(c)
				if e != nil {
					return "", e
				}
				fp := sha256.Sum256(raw)
				parts = append(parts, "CRYPT_HASH("+expression+" USING SHA256)=X'"+hex.EncodeToString(fp[:])+"'")
			}
		}
	}
	return strings.Join(parts, " AND "), nil
}
func (s *Session) dataQuery(ctx context.Context, original *ManagedSession, sql string) ([][]contract.Cell, error) {
	r, e := original.Call(ctx, "execute_query", map[string]any{"sql": sql, "maxRows": 2, "timeoutSecs": s.config.QueryTimeoutSeconds})
	s.observed("data-inspect", r)
	if e != nil {
		return nil, e
	}
	if len(r.Result) > 8<<20 {
		return nil, contract.ErrDataPage
	}
	q, e := agentbridge.DecodeQuery(r, DecodeValue)
	if e != nil {
		return nil, e
	}
	if len(q.SQL.Sets) != 1 || q.SQL.Truncated {
		return nil, contract.ErrDataPage
	}
	return q.SQL.Sets[0].Rows, nil
}
func (s *Session) readDataRow(ctx context.Context, id int64, database, name string, ref contract.RowRef) (out *contract.DataRow, err error) {
	err = s.withRead(ctx, func(ctx context.Context, original *ManagedSession) error {
		t, e := s.resolveData(ctx, original, id, database, name, ref.Object)
		if e != nil {
			return e
		}
		where, e := dataKeyWhere(t, ref)
		if e != nil {
			return e
		}
		projection, e := dataProjection(t, contract.DataEditMaxBytes, true)
		if e != nil {
			return e
		}
		rows, e := s.dataQuery(ctx, original, "SELECT "+projection+" FROM "+quotedName(name)+" WHERE "+where+" ROWS 1 TO 2")
		if e != nil {
			return e
		}
		n := len(t.Columns)
		if len(rows) != 1 || len(rows[0]) != n*3+1 {
			return contract.ErrDataConflict
		}
		size, e := dataLength(rows[0][n*3])
		if e != nil {
			return e
		}
		if size > contract.DataEditMaxBytes {
			return contract.ErrDataEditLimit
		}
		cells, _, fp, e := dataRows(t, rows[0][:n*3], contract.DataEditMaxBytes, true)
		if e != nil {
			return e
		}
		snap := s.dataSnapshot(t, cells, fp, "values")
		if snap == nil {
			return contract.ErrDataReadOnly
		}
		result := &contract.DataRow{Columns: t.Columns, Values: map[string]contract.DataValue{}, Snapshot: snap, PreviewSnapshot: s.dataSnapshot(t, cells, fp, "fingerprints")}
		for i, c := range t.Columns {
			v := cells[i]
			result.Values[c.Name] = contract.DataValue{Kind: v.Kind, Text: v.Text, Bytes: bytes.Clone(v.Bytes), Null: v.Kind == contract.Null, Binary: v.Kind == contract.Binary}
		}
		out = result
		return nil
	})
	if err != nil {
		out = nil
	}
	return
}
func (s *Session) dataChunk(ctx context.Context, id int64, database, name, field string, ref contract.RowRef, offset int64, limit int) (out *contract.FieldChunk, err error) {
	if offset < 0 || offset > 1<<50 || limit < 1 || limit > 1024 {
		return nil, connections.ErrInvalid
	}
	err = s.withRead(ctx, func(ctx context.Context, original *ManagedSession) error {
		t, e := s.resolveData(ctx, original, id, database, name, ref.Object)
		if e != nil {
			return e
		}
		where, e := dataKeyWhere(t, ref)
		if e != nil {
			return e
		}
		var column *contract.StructureColumn
		for i := range t.Columns {
			if t.Columns[i].Name == field {
				column = &t.Columns[i]
				break
			}
		}
		if column == nil {
			return connections.ErrInvalid
		}
		expression, e := dataBytes(*column)
		if e != nil {
			return e
		}
		sql := fmt.Sprintf("SELECT SUBSTRING(%s FROM %d FOR %d),OCTET_LENGTH(%s) FROM %s WHERE %s ROWS 1 TO 2", expression, offset+1, limit, expression, quotedName(name), where)
		rows, e := s.dataQuery(ctx, original, sql)
		if e != nil {
			return e
		}
		if len(rows) != 1 || len(rows[0]) != 2 {
			return contract.ErrDataConflict
		}
		value, length := rows[0][0], rows[0][1]
		result := &contract.FieldChunk{Offset: offset, NextOffset: offset, Binary: column.ValueKind == contract.Binary, Null: value.Kind == contract.Null}
		if result.Null {
			if length.Kind != contract.Null {
				return contract.ErrUnsupported
			}
			out = result
			return nil
		}
		total, e := dataLength(length)
		if e != nil {
			return e
		}
		if value.Kind != contract.Binary || len(value.Bytes) > limit || int64(len(value.Bytes)) != min(int64(limit), max(0, total-offset)) {
			return contract.ErrUnsupported
		}
		data := value.Bytes
		if result.Binary {
			result.Text = "0x" + hex.EncodeToString(data)
		} else {
			// Arbitrary offsets inside UTF-8 code points are not repaired or advanced.
			if len(data) > 0 && data[0]&0xc0 == 0x80 {
				return connections.ErrInvalid
			}
			for len(data) > 0 && !utf8.Valid(data) {
				data = data[:len(data)-1]
			}
			if len(value.Bytes)-len(data) > 3 || len(data) == 0 && offset < total {
				return connections.ErrInvalid
			}
			result.Text = string(data)
		}
		result.TotalUnits = total
		result.NextOffset = offset + int64(len(data))
		result.HasMore = result.NextOffset < total
		out = result
		return nil
	})
	if err != nil {
		out = nil
	}
	return
}
