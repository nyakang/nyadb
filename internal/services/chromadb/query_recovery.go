package chromadb

import (
	"bytes"
	"github.com/nyakang/nyadb/internal/db/contract"
)

// Unexported values hold deep original copies; caller-visible accessors do not
// expose mutable receipts, credentials, requests or replay authority.
type queryRecovery struct {
	namespace       contract.NamespaceRef
	document        uint64
	endpoint        string
	securityBinding string
	unknown         Receipt
}

func (e *queryRecovery) QueryRecoveryScope() contract.NamespaceRef { return e.namespace }
func (e *queryRecovery) QueryRecoveryDocument() uint64             { return e.document }
func (e *queryRecovery) QueryRecoveryBlocksWrites() bool           { return true }
func (l *queryLease) RestoreQueryRecovery(evidence contract.QueryRecoveryEvidence) error {
	e, ok := evidence.(*queryRecovery)
	if !ok || e == nil || e.namespace != l.s.namespace() || e.document != l.document || e.endpoint != l.s.config.Endpoint || e.securityBinding != l.s.securityBinding || !e.unknown.WriteOutcomeUnknown {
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
		a, b := l.unknown, &e.unknown
		if a.Request.Method == b.Request.Method && a.Request.Path == b.Request.Path && bytes.Equal(a.Request.Body, b.Request.Body) && a.Submitted == b.Submitted && a.ResponseComplete == b.ResponseComplete && a.WriteOutcomeUnknown == b.WriteOutcomeUnknown && a.Status == b.Status && a.ContentType == b.ContentType && bytes.Equal(a.Body, b.Body) {
			return nil
		}
		// A different transfer may not replace the first original uncertainty.
		return ErrWriteUnknown
	}
	copy := e.unknown.Clone()
	l.unknown = &copy
	return nil
}

var _ contract.QueryRecoveryLease = (*queryLease)(nil)
