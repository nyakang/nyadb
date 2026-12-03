package dynamodb

import (
	"crypto/tls"
	"github.com/nyakang/nyadb/internal/db/contract"
	"reflect"
)

type queryRecovery struct {
	namespace contract.NamespaceRef
	document  uint64
	binding   string
	trust     *tls.Config
	original  Receipt
}

func (r *queryRecovery) QueryRecoveryScope() contract.NamespaceRef { return r.namespace }
func (r *queryRecovery) QueryRecoveryDocument() uint64             { return r.document }
func (r *queryRecovery) QueryRecoveryBlocksWrites() bool           { return true }

// RestoreQueryRecovery grants no execution and performs no I/O. Only opaque
// evidence for this original document and captured connection may be restored.
func (l *queryLease) RestoreQueryRecovery(evidence contract.QueryRecoveryEvidence) error {
	r, ok := evidence.(*queryRecovery)
	if !ok || r == nil || r.document != l.document || r.namespace != l.s.Namespace("") || r.binding != l.s.binding || !r.original.Submitted || !r.original.WriteOutcomeUnknown || ReadOnly(r.original.Request) {
		return ErrInvalid
	}
	if !l.ops.TryLock() {
		return ErrBusy
	}
	defer l.ops.Unlock()
	if e := l.CheckQueryLease(); e != nil {
		return e
	}
	l.s.mu.Lock()
	trust := l.s.tlsConfig
	l.s.mu.Unlock()
	if !sameTrust(trust, r.trust) || l.client != nil {
		return ErrInvalid
	}
	if l.unknown != nil {
		if !reflect.DeepEqual(l.unknown.original, r.original) {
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
