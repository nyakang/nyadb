package weaviate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func nativeSession(t *testing.T, id int64, cfg connections.WeaviateConfig) *Session {
	t.Helper()
	_, secret := nativeConfig(t)
	s, e := OpenScopedSession(context.Background(), id, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func nativeLease(t *testing.T, s *Session, id uint64) contract.QueryLease {
	t.Helper()
	l, e := s.ReserveQuery(id)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(l.Release)
	return l
}
func nativeSource(t *testing.T, method, path string, body any) string {
	t.Helper()
	s := method + " " + path
	if body != nil {
		s += "\n" + string(rawBody(t, body))
	}
	return s
}
func resultReceipt(t *testing.T, r contract.SQLResult) queryReceipt {
	t.Helper()
	var receipt queryReceipt
	if e := json.Unmarshal([]byte(r.NativeJSON), &receipt); e != nil {
		t.Fatal(e)
	}
	return receipt
}

func TestWeaviateNativeSessionMetadataProjectionAndBounds(t *testing.T) {
	cfg, _ := nativeConfig(t)
	c := nativeClient(t)
	createClass(t, c, "QueryObjects", nil)
	nativeDo(t, c, "POST", "/v1/objects", map[string]any{"class": "QueryObjects", "id": "00000000-0000-4000-8000-000000000201", "properties": map[string]any{"class": "payload-class", "text": "猫😀; SQL is text", "exact": int64(9007199254740993)}, "vector": []int{1, 2, 3}})
	s := nativeSession(t, 131, cfg)
	names, e := s.Namespaces(context.Background())
	if e != nil || len(names) != 1 || names[0].Ref != (contract.NamespaceRef{ProfileID: 131}) {
		t.Fatal(names, e)
	}
	if !s.Capabilities().Documents || s.Capabilities().EditableTables || !s.Capabilities().Query {
		t.Fatal("unexpected native capabilities")
	}
	if _, e = s.Browse(context.Background(), contract.NamespaceRef{ProfileID: 132}); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign profile", e)
	}
	objects, e := s.Browse(context.Background(), names[0].Ref)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, o := range objects {
		if o.Name == "QueryObjects" {
			found = true
			structure, e := s.TableMetadata(context.Background(), o.Ref)
			if e != nil || structure.Incarnation != "" || !strings.Contains(structure.Definition, "properties") {
				t.Fatal(structure, e)
			}
		}
	}
	if !found {
		t.Fatal("native class missing")
	}
	l := nativeLease(t, s, 1)
	if e = l.Preconnect(context.Background()); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ReserveQuery(1); !errors.Is(e, ErrInvalid) {
		t.Fatal("duplicate document", e)
	}
	r, e := l.Execute(context.Background(), "", "QueryObjects")
	if e != nil || len(r.Sets) != 2 || len(r.Sets[0].Rows) != 1 {
		t.Fatal(e, r)
	}
	original := resultReceipt(t, r)
	if original.Namespace != names[0].Ref || original.Document != 1 || !original.Current.ResponseComplete {
		t.Fatal(original)
	}
	// Mutating a sink's cloned cells/columns never mutates retained results.
	sinkCalls := 0
	streamed, e := l.ExecuteStream(context.Background(), "Weaviate", "GET /v1/objects?class=QueryObjects", func(_ int, cols []contract.Column, cells []contract.Cell) error {
		sinkCalls++
		cols[0].Name = "mutated"
		cells[0].Text = "mutated"
		return nil
	})
	if e != nil || sinkCalls != 2 || streamed.Sets[0].Columns[0].Name == "mutated" || streamed.Sets[0].Rows[0][0].Text == "mutated" {
		t.Fatal(e, sinkCalls)
	}
	gql, e := l.Execute(context.Background(), "", nativeSource(t, "POST", "/v1/graphql", map[string]any{"query": "{ Get { QueryObjects { text exact _additional { id vector } } } }"}))
	if e != nil || len(gql.Sets) != 2 {
		t.Fatal(e, gql)
	}
	// Preserve a complete response even when a single projected cell is too large.
	createClass(t, c, "QueryLongObjects", nil)
	long := strings.Repeat("猫", (1<<20)/3+1)
	nativeDo(t, c, "POST", "/v1/objects", map[string]any{"class": "QueryLongObjects", "id": "00000000-0000-4000-8000-000000000202", "properties": map[string]any{"text": long}, "vector": []int{1, 2, 3}})
	bounded, e := l.Execute(context.Background(), "", "QueryLongObjects")
	if !errors.Is(e, ErrBounds) || len(bounded.Sets) != 1 || !resultReceipt(t, bounded).Current.ResponseComplete {
		t.Fatal("projection bound lost original receipt", e)
	}
	if e = l.(contract.QueryLeaseStatus).CheckQueryLease(); e != nil {
		t.Fatal("projection retired healthy executor", e)
	}
	sinkErr := errors.New("original export sink failed")
	writeSource := nativeSource(t, "POST", "/v1/objects", map[string]any{"class": "QueryObjects", "id": "00000000-0000-4000-8000-000000000203", "properties": map[string]any{"text": "sink-once"}, "vector": []int{1, 2, 3}})
	sinkResult, e := l.ExecuteStream(context.Background(), "", writeSource, func(int, []contract.Column, []contract.Cell) error { return sinkErr })
	if !errors.Is(e, sinkErr) || !resultReceipt(t, sinkResult).Current.ResponseComplete || resultReceipt(t, sinkResult).Current.WriteOutcomeUnknown {
		t.Fatal(e)
	}
	evidence(t, "native131-session.json", map[string]any{"namespaces": names, "objects": objects, "query": r, "graphql": gql, "bounded_receipt_complete": true, "sink_receipt": sinkResult, "native_class_has_no_incarnation": true})
	l.Release()
	if _, e = l.Execute(context.Background(), "", "GET /v1/meta"); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Browse(context.Background(), names[0].Ref); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal(e)
	}
}

func TestWeaviateNativeQueryPartialReceiptRecoveryAndIsolation(t *testing.T) {
	cfg, _ := nativeConfig(t)
	direct := nativeClient(t)
	createClass(t, direct, "QueryPartialObjects", nil)
	s := nativeSession(t, 1312, cfg)
	l := nativeLease(t, s, 1)
	source := nativeSource(t, "POST", "/v1/batch/objects", map[string]any{"objects": []any{
		map[string]any{"class": "QueryPartialObjects", "id": "00000000-0000-4000-8000-000000000210", "properties": map[string]any{"text": "good"}, "vector": []int{1, 2, 3}},
		map[string]any{"class": "QueryPartialObjects", "id": "00000000-0000-4000-8000-000000000211", "properties": map[string]any{"exact": "bad"}, "vector": []int{1, 2, 3}},
	}})
	first, e := l.Execute(context.Background(), "", source)
	if !errors.Is(e, contract.ErrSQLSessionLost) || !errors.Is(e, ErrBusiness) || first.Recovery == nil || first.Steps[0].State != "uncertain" {
		t.Fatal(e, first)
	}
	saved := resultReceipt(t, first)
	if saved.Unknown == nil || saved.Current.Status != 200 || !saved.Current.ResponseComplete {
		t.Fatal(saved)
	}
	replacement, e := l.Replace()
	if e != nil {
		t.Fatal(e)
	}
	defer replacement.Release()
	read, e := replacement.Execute(context.Background(), "", "QueryPartialObjects")
	if e != nil || len(read.Sets[0].Rows) != 1 || read.Recovery == nil {
		t.Fatal(e, read)
	}
	blocked, e := replacement.Execute(context.Background(), "", source)
	if !errors.Is(e, ErrWriteUnknown) || blocked.Steps[0].State != "not_started" || resultReceipt(t, blocked).Current.Submitted {
		t.Fatal(e, blocked)
	}
	if string(resultReceipt(t, read).Unknown.Body) != string(saved.Unknown.Body) {
		t.Fatal("later read replaced original unknown")
	}
	// Recovery can cross a disconnected original-profile session, never profiles,
	// documents, endpoints, or authentication modes. No request is executed here.
	other := nativeSession(t, 1313, cfg)
	wrong := nativeLease(t, other, 1)
	if e = wrong.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.Recovery); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	wrongDoc := nativeLease(t, s, 2)
	if e = wrongDoc.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.Recovery); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	s.Close()
	fresh := nativeSession(t, 1312, cfg)
	restored := nativeLease(t, fresh, 1)
	if e = restored.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.Recovery); e != nil {
		t.Fatal(e)
	}
	if e = restored.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.Recovery); e != nil {
		t.Fatal("idempotent same evidence", e)
	}
	again, e := restored.Execute(context.Background(), "", "QueryPartialObjects")
	if e != nil || again.Recovery == nil || len(again.Sets[0].Rows) != 1 {
		t.Fatal(e)
	}
	blocked, e = restored.Execute(context.Background(), "", source)
	if !errors.Is(e, ErrWriteUnknown) {
		t.Fatal(e)
	}
	evidence(t, "native131-partial.json", map[string]any{"original": first, "read": read, "blocked": blocked, "restored": again, "no_replay": true, "cross_profile_document_rejected": true})
}

func TestWeaviateNativeQueryOriginalLossCancellationCloseAndDisconnect(t *testing.T) {
	direct := nativeClient(t)
	createClass(t, direct, "QueryFaultObjects", nil)
	for i, mode := range []string{"loss", "cancel", "close", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			cfg, _ := nativeConfig(t)
			cfg.Endpoint = os.Getenv("NYADB_WEAVIATE_FAULT_ENDPOINT")
			s := nativeSession(t, int64(1320+i), cfg)
			l := nativeLease(t, s, 1)
			id := fmt.Sprintf("00000000-0000-4000-8000-%012d", 300+i)
			source := nativeSource(t, "POST", "/v1/objects", map[string]any{"class": "QueryFaultObjects", "id": id, "properties": map[string]any{"text": "fault131-" + mode}, "vector": []int{1, 2, 3}})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type execution struct {
				result contract.SQLResult
				err    error
			}
			done := make(chan execution, 1)
			go func() { r, e := l.Execute(ctx, "", source); done <- execution{r, e} }()
			until := time.Now().Add(10 * time.Second)
			for {
				if _, e := os.Stat(filepath.Join(os.Getenv("NYADB_WEAVIATE_EVIDENCE"), "fault131-"+mode+".json")); e == nil {
					break
				}
				if time.Now().After(until) {
					t.Fatal("original write not acknowledged")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if mode == "cancel" {
				cancel()
			}
			if mode == "close" {
				l.Release()
			}
			if mode == "disconnect" {
				s.Close()
			}
			var got execution
			select {
			case got = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("original executor did not settle")
			}
			if !errors.Is(got.err, contract.ErrSQLSessionLost) || got.result.Recovery == nil || got.result.Steps[0].State != "uncertain" {
				t.Fatal(got.err, got.result)
			}
			original := resultReceipt(t, got.result)
			if original.Current.ResponseComplete || !original.Current.WriteOutcomeUnknown {
				t.Fatal(original)
			}
			s.Close()
			fresh := nativeSession(t, int64(1320+i), cfg)
			recovered := nativeLease(t, fresh, 1)
			if e := recovered.(contract.QueryRecoveryLease).RestoreQueryRecovery(got.result.Recovery); e != nil {
				t.Fatal(e)
			}
			read, e := recovered.Execute(context.Background(), "", "GET /v1/objects/QueryFaultObjects/"+id)
			if e != nil || read.Recovery == nil {
				t.Fatal(e)
			}
			blocked, e := recovered.Execute(context.Background(), "", source)
			if !errors.Is(e, ErrWriteUnknown) || resultReceipt(t, blocked).Current.Submitted {
				t.Fatal(e)
			}
			evidence(t, "native131-"+mode+".json", map[string]any{"original": got.result, "read": read, "blocked": blocked, "original_executor_returned": true, "explicit_recovery_no_replay": true})
		})
	}
}

func TestWeaviateNativeQueryReadLossHasNoWriteUncertainty(t *testing.T) {
	direct := nativeClient(t)
	createClass(t, direct, "QueryReadObjects", nil)
	object := map[string]any{"class": "QueryReadObjects", "id": "00000000-0000-4000-8000-000000000401", "properties": map[string]any{"text": "read-original"}, "vector": []int{1, 2, 3}}
	nativeDo(t, direct, "POST", "/v1/objects", object)
	cfg, _ := nativeConfig(t)
	cfg.Endpoint = os.Getenv("NYADB_WEAVIATE_FAULT_ENDPOINT")
	s := nativeSession(t, 1340, cfg)
	l := nativeLease(t, s, 1)
	result, e := l.Execute(context.Background(), "", "GET /v1/objects/QueryReadObjects/00000000-0000-4000-8000-000000000401?fault131-read=1")
	if !errors.Is(e, contract.ErrSQLSessionLost) || result.Recovery != nil || result.Steps[0].State != "interrupted" || resultReceipt(t, result).Current.WriteOutcomeUnknown {
		t.Fatal(e, result)
	}
	replaced, e := l.Replace()
	if e != nil {
		t.Fatal(e)
	}
	defer replaced.Release()
	object["id"] = "00000000-0000-4000-8000-000000000402"
	object["properties"] = map[string]any{"text": "explicit-new-write"}
	write, e := replaced.Execute(context.Background(), "", nativeSource(t, "POST", "/v1/objects", object))
	if e != nil || write.Recovery != nil || !resultReceipt(t, write).Current.ResponseComplete {
		t.Fatal(e, write)
	}
	evidence(t, "native131-read-loss.json", map[string]any{"read": result, "explicit_write": write, "read_failure_has_no_unknown_write": true})
}
