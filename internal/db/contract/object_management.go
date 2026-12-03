package contract

import (
	"bytes"
	"context"
	"errors"
	"slices"
)

var (
	ErrObjectManagementChanged      = errors.New("original object observation changed; read it again")
	ErrObjectManagementSettled      = errors.New("original object operation was attempted; retain its receipt without replay")
	ErrObjectManagementConfirmation = errors.New("confirm the original name and acknowledge non-atomic mutation by name")
)

// Native object operations preserve the real database/collection hierarchy.
// IDs are observed incarnations, not conditional mutation or CAS parameters.
type ObjectManagementRequest struct {
	Method, Path string
	Body         []byte
}
type ObjectManagementReceipt struct {
	Request                                     ObjectManagementRequest
	Submitted, ResponseComplete, OutcomeUnknown bool
	Status                                      int
	ContentType                                 string
	Body                                        []byte
}
type ObjectManagementSnapshot struct {
	Object                                          ObjectRef
	Destination                                     string // A collection name within the original database.
	Sequence                                        uint64 // Lease-local observation sequence, never a public generation.
	DatabaseExists, ObjectExists, DestinationExists bool
	DatabaseID, ObjectID, DestinationID             string
	Collections                                     []string
	Reads                                           []ObjectManagementReceipt
}
type ObjectManagementDraft struct{ Action, Destination string }
type ObjectManagementPreview struct {
	Object        ObjectRef
	Generation    uint64
	Draft         ObjectManagementDraft
	Before        ObjectManagementSnapshot
	Request       ObjectManagementRequest
	NonAtomicName bool
}
type ObjectManagementConfirmation struct {
	Name                string
	AcceptNonAtomicName bool
}

// State describes the original attempt only: not_submitted, completed,
// rejected or unknown. A native rejection is not proof of zero server effects.
// Verification never changes State or supplies a missing acknowledgement.
type ObjectManagementResult struct {
	State                                      string
	Preview                                    ObjectManagementPreview
	Preflight, Verification                    ObjectManagementSnapshot
	Receipt                                    ObjectManagementReceipt
	ReceiptConfirmed, HasVerification, Matched bool
	Recovery                                   ObjectManagementRecoveryEvidence `json:"-"`
}

// Recovery evidence is immutable adapter-owned authority, never reconstructed
// from a receipt file. Reserving a verifier performs no I/O and cannot submit.
type ObjectManagementRecoveryEvidence interface {
	Object() ObjectRef
}
type ObjectManagementVerification struct {
	Generation uint64
	Snapshot   ObjectManagementSnapshot
	Matched    bool
}

func (v ObjectManagementVerification) Clone() ObjectManagementVerification {
	v.Snapshot = v.Snapshot.Clone()
	return v
}

type ObjectManagementVerificationLease interface {
	Object() ObjectRef
	Generation() uint64
	Verify(context.Context) (ObjectManagementVerification, error)
	Close() error
}
type ObjectManagementRecoveryProvider interface {
	RecoverObjectManagement(ObjectManagementRecoveryEvidence) (ObjectManagementVerificationLease, error)
}
type ObjectManagementObservation interface {
	Snapshot() ObjectManagementSnapshot
}
type ObjectManagementPlan interface {
	Preview() ObjectManagementPreview
}
type ObjectManagementLease interface {
	Object() ObjectRef
	Generation() uint64
	Read(context.Context, string) (ObjectManagementObservation, error)
	Prepare(ObjectManagementObservation, ObjectManagementDraft) (ObjectManagementPlan, error)
	Submit(context.Context, ObjectManagementPlan, ObjectManagementConfirmation) (ObjectManagementResult, error)
	Verify(context.Context) (ObjectManagementResult, error)
	Close() error
}
type ObjectManagementProvider interface {
	SupportsObjectManagement(ObjectRef, string) bool
	ReserveObjectManagement(ObjectRef) (ObjectManagementLease, error)
}

func (r ObjectManagementRequest) Clone() ObjectManagementRequest {
	r.Body = bytes.Clone(r.Body)
	return r
}
func (r ObjectManagementReceipt) Clone() ObjectManagementReceipt {
	r.Request = r.Request.Clone()
	r.Body = bytes.Clone(r.Body)
	return r
}
func (s ObjectManagementSnapshot) Clone() ObjectManagementSnapshot {
	s.Collections = slices.Clone(s.Collections)
	s.Reads = slices.Clone(s.Reads)
	for i := range s.Reads {
		s.Reads[i] = s.Reads[i].Clone()
	}
	return s
}
func (p ObjectManagementPreview) Clone() ObjectManagementPreview {
	p.Before = p.Before.Clone()
	p.Request = p.Request.Clone()
	return p
}
func (r ObjectManagementResult) Clone() ObjectManagementResult {
	r.Preview = r.Preview.Clone()
	r.Preflight = r.Preflight.Clone()
	r.Verification = r.Verification.Clone()
	r.Receipt = r.Receipt.Clone()
	return r
}
