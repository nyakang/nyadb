package milvus

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func managementMissing(err error, code int64) bool {
	var e *BusinessError
	return errors.As(err, &e) && e.Code == code
}
func (l *objectManagementLease) observe(ctx context.Context, c *Client, destination string) (contract.ObjectManagementSnapshot, error) {
	out := contract.ObjectManagementSnapshot{Object: l.object, Destination: destination}
	record := func(r Receipt) { out.Reads = append(out.Reads, managementReceipt(r)) }
	database := func() (string, bool, error) {
		r, e := c.native(ctx, "databases/describe", map[string]any{"dbName": l.object.Catalog})
		record(r)
		if managementMissing(e, 800) {
			return "", false, nil
		}
		if e != nil {
			return "", false, e
		}
		body, e := envelope(r.Body)
		if e != nil {
			return "", false, e
		}
		var v struct {
			DbName string
			DbID   json.RawMessage
		}
		if decode(body["data"], &v) != nil || v.DbName != l.object.Catalog {
			return "", false, ErrProtocol
		}
		id, e := unsigned(v.DbID, 64)
		if e != nil || id == 0 {
			return "", false, ErrProtocol
		}
		return strconv.FormatUint(id, 10), true, nil
	}
	id, exists, e := database()
	out.DatabaseID, out.DatabaseExists = id, exists
	if e != nil || !exists {
		return out, e
	}
	names, r, e := c.Collections(ctx, l.object.Catalog)
	record(r)
	if e != nil {
		return out, e
	}
	out.Collections = slices.Clone(names)
	if l.object.Kind == "database" {
		out.ObjectID, out.ObjectExists = id, true
	} else {
		collection := func(name string) (string, bool, error) {
			r, e := c.native(ctx, "collections/describe", map[string]any{"dbName": l.object.Catalog, "collectionName": name})
			record(r)
			if managementMissing(e, 100) {
				return "", false, nil
			}
			if e != nil {
				return "", false, e
			}
			body, e := envelope(r.Body)
			if e != nil {
				return "", false, e
			}
			var v struct {
				CollectionName string
				CollectionID   json.RawMessage
			}
			if decode(body["data"], &v) != nil || v.CollectionName != name {
				return "", false, ErrProtocol
			}
			id, e := unsigned(v.CollectionID, 64)
			if e != nil || id == 0 {
				return "", false, ErrProtocol
			}
			return strconv.FormatUint(id, 10), true, nil
		}
		out.ObjectID, out.ObjectExists, e = collection(l.object.Name)
		if e != nil {
			return out, e
		}
		if destination != "" {
			out.DestinationID, out.DestinationExists, e = collection(destination)
			if e != nil {
				return out, e
			}
		}
	}
	final, present, e := database()
	if e != nil {
		return out, e
	}
	if !present || final != id {
		return out, contract.ErrObjectManagementChanged
	}
	return out, nil
}
func managementSame(before, after contract.ObjectManagementSnapshot, action string) bool {
	if before.Object != after.Object || !after.DatabaseExists || !after.ObjectExists || before.DatabaseID != after.DatabaseID || before.ObjectID != after.ObjectID {
		return false
	}
	if action == "rename_collection" {
		return before.Destination == after.Destination && !after.DestinationExists
	}
	if action == "drop_database" {
		return len(after.Collections) == 0
	}
	return true
}
func managementMatched(p contract.ObjectManagementPreview, after contract.ObjectManagementSnapshot) bool {
	if p.Draft.Action == "drop_database" {
		return !after.DatabaseExists
	}
	if !after.DatabaseExists || after.DatabaseID != p.Before.DatabaseID {
		return false
	}
	if p.Draft.Action == "rename_collection" {
		return !after.ObjectExists && after.DestinationExists && after.DestinationID == p.Before.ObjectID
	}
	return !after.ObjectExists
}
