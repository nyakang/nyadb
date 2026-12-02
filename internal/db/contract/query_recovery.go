package contract

import "errors"

var ErrQueryWriteUnknown = errors.New("original document has an uncertain write; further writes are blocked")

// QueryRecoveryEvidence is immutable original evidence carried by one result.
// It grants no execution authority. Adapters accept only their own evidence for
// the same original profile, native namespace and document identity.
type QueryRecoveryEvidence interface {
	QueryRecoveryScope() NamespaceRef
	QueryRecoveryDocument() uint64
	QueryRecoveryBlocksWrites() bool
}

// QueryRecoveryLease restores evidence without I/O or replay, before a new
// physical connection is opened. A provider may reject foreign evidence.
type QueryRecoveryLease interface {
	RestoreQueryRecovery(QueryRecoveryEvidence) error
}
