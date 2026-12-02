package influxdb

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type dataReadReceipt struct {
	Object                              contract.ObjectRef
	Language, Strategy                  string
	Metadata, Queries, VerifiedMetadata []Receipt
	Complete                            bool
	bytes                               int
}

func (r *dataReadReceipt) append(target *[]Receipt, receipts ...Receipt) error {
	for _, receipt := range receipts {
		size := 2*(len(receipt.Request)+len(receipt.Body)) + 2048
		if size > ResponseLimit-r.bytes {
			return ErrBounds
		}
		r.bytes += size
		*target = append(*target, receipt)
	}
	return nil
}
func (r *dataReadReceipt) json() string { raw, _ := json.Marshal(r); return string(raw) }

// DataReadError retains bounded original read evidence without putting native
// data or statements into the error text. A failed read is never a partial page.
type DataReadError struct {
	NativeJSON string
	Err        error
}

func (e *DataReadError) Error() string {
	return "InfluxDB data read failed; inspect original read receipt"
}
func (e *DataReadError) Unwrap() error { return e.Err }

func readData(ctx context.Context, c *Client, object contract.ObjectRef, o contract.DataOptions) (columns []contract.StructureColumn, points []dataPoint, trace *dataReadReceipt, err error) {
	trace = &dataReadReceipt{Object: object, Language: InfluxQL, Strategy: "native_fields"}
	defer func() {
		if err != nil {
			err = &DataReadError{NativeJSON: trace.json(), Err: err}
		}
	}()
	native, receipts, e := c.columns(ctx, object.Catalog, object.Name, false)
	if err = trace.append(&trace.Metadata, receipts...); err != nil {
		return
	}
	if err = e; err != nil {
		return
	}
	plan, e := planData(native)
	if err = e; err != nil {
		return
	}
	columns = plan.columns
	if plan.mixed {
		trace.Strategy = "typed_identity_then_exact_nanosecond"
	}
	query := plan.query(object.Name, "", dataOrder(o), plan.mixed, o.Limit, o.Offset)
	result, receipt, e := c.influxQL(ctx, object.Catalog, query, true)
	if err = trace.append(&trace.Queries, receipt); err != nil {
		return
	}
	if err = e; err != nil {
		return
	}
	points, e = decodeDataPoints(result, plan, plan.mixed, object.Name)
	if err = e; err != nil {
		return
	}
	if o.Limit > 0 && len(points) > o.Limit {
		err = ErrProtocol
		return
	}
	if plan.mixed {
		// A native type cast discovers identities but may coerce integer/float
		// values. Restrict original field reads to each observed time so the server
		// selects that time's shards instead of merging incompatible shard types.
		byTime := map[int64]map[string]dataPoint{}
		for i, point := range points {
			if err = ctx.Err(); err != nil {
				return
			}
			originals, ok := byTime[point.ns]
			if !ok {
				// Bound fan-out as well as bytes; never return a truncated expansion.
				if len(byTime) >= 2048 {
					err = ErrBounds
					return
				}
				query = plan.query(object.Name, "time = "+strconv.FormatInt(point.ns, 10), dataOrder(o), false, 0, 0)
				result, receipt, e = c.influxQL(ctx, object.Catalog, query, true)
				if err = trace.append(&trace.Queries, receipt); err != nil {
					return
				}
				if err = e; err != nil {
					return
				}
				var rows []dataPoint
				rows, e = decodeDataPoints(result, plan, false, object.Name)
				if err = e; err != nil {
					return
				}
				originals = map[string]dataPoint{}
				for _, row := range rows {
					if row.ns != point.ns {
						err = ErrProtocol
						return
					}
					originals[row.identity] = row
				}
				byTime[point.ns] = originals
			}
			original, ok := originals[point.identity]
			if !ok {
				err = contract.ErrDataConflict
				return
			}
			points[i] = original
		}
	}
	verified, receipts, e := c.columns(ctx, object.Catalog, object.Name, false)
	if err = trace.append(&trace.VerifiedMetadata, receipts...); err != nil {
		return
	}
	if err = e; err != nil {
		return
	}
	if !reflect.DeepEqual(native, verified) {
		err = contract.ErrDataConflict
		return
	}
	if err = ctx.Err(); err != nil {
		return
	}
	trace.Complete = true
	return
}
