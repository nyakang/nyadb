package influxdb

import (
	"context"
	"encoding/json"
	"github.com/nyakang/nyadb/internal/db/contract"
	"reflect"
	"strings"
)

// Reserve enough room before each native call to retain even its maximum
// bounded response. An original dispatched write receipt is never discarded.
const deleteReceiptLimit = 128 << 20
const deleteReceiptReserve = 2*(ResponseLimit+RequestLimit) + 4096

type deleteTrace struct {
	Object   contract.ObjectRef
	Scope    string
	Receipts []Receipt
	bytes    int
}

func (t *deleteTrace) reserve(n int) error {
	if n*deleteReceiptReserve > deleteReceiptLimit-t.bytes {
		return ErrBounds
	}
	return nil
}
func (t *deleteTrace) add(rs ...Receipt) {
	for _, r := range rs {
		t.Receipts = append(t.Receipts, r.Clone())
		t.bytes += 2*(len(r.Request)+len(r.Body)) + 4096
	}
}
func (t *deleteTrace) json() string { b, _ := json.Marshal(t); return string(b) }
func (l *dataLease) checkDeleteTarget(ctx context.Context, c *Client, columns []contract.StructureColumn, target deleteTarget, absent bool, trace *deleteTrace) error {
	if e := trace.reserve(2); e != nil {
		return e
	}
	native, receipts, e := c.columns(ctx, l.object.Catalog, l.object.Name, false)
	trace.add(receipts...)
	if e != nil {
		return e
	}
	// Deleting the last point can remove native tag/field metadata. The
	// absence probe therefore keeps the original predicate and selects every
	// field; it must not depend on rebuilding a now empty projection.
	var plan *dataPlan
	query := "SELECT * FROM " + quoteIdentifier(l.object.Name) + " WHERE " + target.Where + " LIMIT 2"
	if absent {
		for _, n := range native {
			found := false
			for _, original := range columns {
				if original.Name == n.Name && original.Extra == "influxdb:"+n.Role && (n.Role != "field" || original.DataType == strings.Join(n.FieldTypes, " / ")) {
					found = true
					break
				}
			}
			if !found {
				return contract.ErrDataConflict
			}
		}
	} else {
		plan, e = planData(native)
		if e != nil {
			return e
		}
		if !reflect.DeepEqual(plan.columns, columns) {
			return contract.ErrDataConflict
		}
		query = plan.query(l.object.Name, target.Where, "ASC", false, 2, 0)
	}
	if e = trace.reserve(1); e != nil {
		return e
	}
	result, receipt, e := c.influxQL(ctx, l.object.Catalog, query, true)
	trace.add(receipt)
	if e != nil {
		return e
	}
	if absent {
		if len(result.Statements) != 1 {
			return ErrProtocol
		}
		for _, series := range result.Statements[0].Series {
			if len(series.Values) != 0 {
				return contract.ErrDataConflict
			}
		}
	} else {
		points, err := decodeDataPoints(result, plan, false, l.object.Name)
		if err != nil {
			return err
		}
		if len(points) != 1 || !reflect.DeepEqual(points[0].cells, target.Values) {
			return contract.ErrDataConflict
		}
	}
	if e = trace.reserve(2); e != nil {
		return e
	}
	verified, receipts, e := c.columns(ctx, l.object.Catalog, l.object.Name, false)
	trace.add(receipts...)
	if e != nil {
		return e
	}
	if !reflect.DeepEqual(native, verified) {
		return contract.ErrDataConflict
	}
	return ctx.Err()
}
