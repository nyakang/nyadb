package milvus

import (
	"encoding/json"
	"github.com/nyakang/nyadb/internal/db/contract"
	"reflect"
	"strings"
)

// Requests execute at connection scope. Only exact known routes and canonical
// native dbName establish a catalog; global/unknown requests stay connection-wide.
func requestScope(profile int64, r Request) contract.NamespaceRef {
	n := contract.NamespaceRef{ProfileID: profile}
	if r.Method != "POST" {
		return n
	}
	switch r.Path {
	case "/v2/vectordb/entities/query", "/v2/vectordb/entities/get", "/v2/vectordb/entities/search", "/v2/vectordb/entities/advanced_search",
		"/v2/vectordb/entities/insert", "/v2/vectordb/entities/upsert", "/v2/vectordb/entities/delete",
		"/v2/vectordb/collections/list", "/v2/vectordb/collections/describe", "/v2/vectordb/collections/create", "/v2/vectordb/collections/drop":
	default:
		return n
	}
	var body map[string]json.RawMessage
	if decode(r.Body, &body) != nil || body == nil {
		return n
	}
	for k := range body {
		if strings.EqualFold(k, "dbName") && k != "dbName" {
			return n
		}
	}
	db := "default"
	if v, ok := body["dbName"]; ok {
		if decode(v, &db) != nil || !validName(db) {
			return n
		}
	}
	n.Catalog = db
	return n
}

type queryRecovery struct {
	namespace contract.NamespaceRef
	document  uint64
	binding   string
	original  Receipt
}

func (r *queryRecovery) QueryRecoveryScope() contract.NamespaceRef { return r.namespace }
func (r *queryRecovery) QueryRecoveryDocument() uint64             { return r.document }
func (r *queryRecovery) QueryRecoveryBlocksWrites() bool           { return true }
func (l *queryLease) RestoreQueryRecovery(evidence contract.QueryRecoveryEvidence) error {
	r, ok := evidence.(*queryRecovery)
	if !ok || r == nil || r.document != l.document || r.namespace.ProfileID != l.s.profileID || r.binding != l.s.binding || !r.original.Submitted || !r.original.WriteOutcomeUnknown || r.namespace != requestScope(l.s.profileID, r.original.Request) {
		return ErrInvalid
	}
	if !l.ops.TryLock() {
		return ErrBusy
	}
	defer l.ops.Unlock()
	if e := l.CheckQueryLease(); e != nil {
		return e
	}
	if l.client != nil {
		return ErrInvalid
	}
	if l.unknown != nil {
		if !reflect.DeepEqual(l.unknown, r) {
			return contract.ErrQueryWriteUnknown
		}
		return nil
	}
	copy := *r
	copy.original = r.original.Clone()
	l.unknown = &copy
	return nil
}

var _ contract.QueryRecoveryLease = (*queryLease)(nil)
