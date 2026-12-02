package influxdb

import (
	"bytes"
	"github.com/nyakang/nyadb/internal/db/contract"
)

type queryRecovery struct {
	namespace         contract.NamespaceRef
	document          uint64
	language, binding string
	original          Receipt
}

func (r *queryRecovery) QueryRecoveryScope() contract.NamespaceRef { return r.namespace }
func (r *queryRecovery) QueryRecoveryDocument() uint64             { return r.document }
func (r *queryRecovery) QueryRecoveryBlocksWrites() bool           { return true }
func (l *queryLease) RestoreQueryRecovery(evidence contract.QueryRecoveryEvidence) error {
	r, ok := evidence.(*queryRecovery)
	if !ok || r == nil || r.document != l.document || r.namespace.ProfileID != l.s.profileID || r.namespace.Schema != "" || r.namespace.Catalog != "" && !validIdentity(r.namespace.Catalog) || r.language != l.s.language || r.binding != l.s.binding || !r.original.Submitted {
		return ErrInvalid
	}
	if !l.ops.TryLock() {
		return ErrBusy
	}
	defer l.ops.Unlock()
	if err := l.CheckQueryLease(); err != nil {
		return err
	}
	if l.client != nil {
		return ErrInvalid
	}
	if l.unknown != nil {
		a, b := l.unknown, r
		if a.namespace != b.namespace || a.original.Method != b.original.Method || a.original.Path != b.original.Path || !bytes.Equal(a.original.Request, b.original.Request) || !bytes.Equal(a.original.Body, b.original.Body) || a.original.Status != b.original.Status || a.original.ResponseComplete != b.original.ResponseComplete {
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
