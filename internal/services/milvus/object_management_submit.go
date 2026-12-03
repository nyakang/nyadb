package milvus

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func (l *objectManagementLease) Submit(ctx context.Context, plan contract.ObjectManagementPlan, confirmation contract.ObjectManagementConfirmation) (result contract.ObjectManagementResult, err error) {
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return result, e
	}
	defer done()
	l.mu.Lock()
	p, ok := plan.(*objectManagementPlan)
	if l.last != nil {
		l.mu.Unlock()
		return result, contract.ErrObjectManagementSettled
	}
	if !ok || p == nil || p.owner != l || p != l.plan || p.observation != l.observation || p.consumed {
		l.mu.Unlock()
		return result, contract.ErrObjectManagementChanged
	}
	if confirmation.Name != l.object.Name || !confirmation.AcceptNonAtomicName {
		l.mu.Unlock()
		return result, contract.ErrObjectManagementConfirmation
	}
	p.consumed = true
	result = contract.ObjectManagementResult{State: "not_submitted", Preview: p.preview.Clone()}
	l.mu.Unlock()
	defer func() {
		result.Recovery = &objectManagementRecovery{object: l.object, binding: l.s.managementBinding, preview: result.Preview.Clone()}
		l.mu.Lock()
		saved := result.Clone()
		l.last = &saved
		l.observation = nil
		l.plan = nil
		l.mu.Unlock()
	}()
	c, e := l.client()
	if e != nil {
		return result, e
	}
	defer c.Close()
	result.Preflight, e = l.observe(ctx, c, p.preview.Draft.Destination)
	if e != nil {
		return result, e
	}
	if !managementSame(p.preview.Before, result.Preflight, p.preview.Draft.Action) {
		return result, contract.ErrObjectManagementChanged
	}
	r, e := c.Do(ctx, Request{Method: p.preview.Request.Method, Path: p.preview.Request.Path, Body: p.preview.Request.Body})
	result.Receipt = managementReceipt(r)
	if !r.Submitted {
		return result, e
	}
	result.State = "unknown"
	if e != nil {
		var native *BusinessError
		// Native permission failures use HTTP 403 as well as a Milvus error
		// envelope. A complete native rejection remains distinct from an
		// interrupted or generic HTTP reply; it still never permits replay.
		if r.ResponseComplete && r.Status == http.StatusForbidden {
			media, _, mediaErr := mime.ParseMediaType(r.ContentType)
			_, nativeErr := envelope(r.Body)
			if mediaErr == nil && media == "application/json" && errors.As(nativeErr, &native) {
				e = errors.Join(e, nativeErr)
			}
		}
		if r.ResponseComplete && errors.As(e, &native) {
			result.State = "rejected"
		}
		return result, e
	}
	body, e := envelope(r.Body)
	if e != nil {
		return result, e
	}
	// All three native endpoints acknowledge with an object. A syntactically
	// valid envelope without that payload is not an accepted completion.
	var data map[string]json.RawMessage
	if !r.ResponseComplete || decode(body["data"], &data) != nil || data == nil {
		result.Receipt.OutcomeUnknown = true
		return result, ErrProtocol
	}
	result.State = "completed"
	result.ReceiptConfirmed = true
	return result, nil
}
func (l *objectManagementLease) Verify(ctx context.Context) (result contract.ObjectManagementResult, err error) {
	ctx, done, e := l.begin(ctx)
	if e != nil {
		return result, e
	}
	defer done()
	l.mu.Lock()
	if l.last == nil {
		l.mu.Unlock()
		return result, ErrInvalid
	}
	result = l.last.Clone()
	l.mu.Unlock()
	// Each explicit read preserves the original acknowledgement independently.
	result.HasVerification = false
	result.Matched = false
	c, e := l.client()
	if e != nil {
		return result, e
	}
	defer c.Close()
	result.Verification, e = l.observe(ctx, c, result.Preview.Draft.Destination)
	if e == nil {
		result.HasVerification = true
		result.Matched = managementMatched(result.Preview, result.Verification)
	}
	l.mu.Lock()
	saved := result.Clone()
	l.last = &saved
	l.mu.Unlock()
	return result, e
}
