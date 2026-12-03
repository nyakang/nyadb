package dbruntime_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/services/milvus"
)

// Use the public Milvus profile and built-in provider against owned native TLS
// upstreams. Fault gateways retain the actual original response without replay.
func TestMilvusObjectManagementRuntime(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_MANAGEMENT_RUNTIME_IT") != "1" {
		t.Skip("owned native runtime fixture required")
	}
	raw, err := os.ReadFile(os.Getenv("NYADB_MILVUS_DEPLOYMENT_FIXTURE"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Password, CA, Evidence string
		Targets                []struct {
			Mode     int
			Endpoint string
		}
	}
	if json.Unmarshal(raw, &f) != nil || len(f.Targets) != 2 {
		t.Fatal("fixture")
	}
	pem, err := os.ReadFile(f.CA)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("CA")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	endpoint := f.Targets[0].Endpoint
	native := func(t *testing.T, op string, body any) json.RawMessage {
		t.Helper()
		b, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		req, e := http.NewRequestWithContext(t.Context(), "POST", endpoint+"/v2/vectordb/"+op, bytes.NewReader(b))
		if e != nil {
			t.Fatal(e)
		}
		req.Header.Set("Authorization", "Bearer root:"+f.Password)
		req.Header.Set("Content-Type", "application/json")
		res, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		b, e = io.ReadAll(io.LimitReader(res.Body, milvus.ResponseLimit))
		if e != nil {
			t.Fatal(e)
		}
		var v struct {
			Code int
			Data json.RawMessage
		}
		if json.Unmarshal(b, &v) != nil || v.Code != 0 || res.StatusCode != 200 || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 {
			t.Fatalf("native %s: %s", op, b)
		}
		return b
	}
	for _, action := range []string{"rename_collection", "drop_collection", "drop_database"} {
		for _, mode := range []string{"complete", "replace", "cancel", "disconnect", "close"} {
			t.Run(action+"_"+mode, func(t *testing.T) {
				db := "runtime172_" + action + "_" + mode
				native(t, "databases/create", map[string]any{"dbName": db})
				if action != "drop_database" {
					native(t, "collections/create", map[string]any{"dbName": db, "collectionName": "source", "dimension": 2, "metricType": "COSINE", "idType": "Int64", "autoID": false})
				}
				var writes, calls atomic.Int32
				var verifyGate atomic.Bool
				verifyStarted := make(chan json.RawMessage, 1)
				verifyRelease := make(chan struct{})
				defer close(verifyRelease)
				observed := make(chan []byte, 1)
				release := make(chan struct{})
				proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					b, e := io.ReadAll(io.LimitReader(r.Body, milvus.RequestLimit))
					if e != nil {
						http.Error(w, "input", 502)
						return
					}
					req, e := http.NewRequestWithContext(r.Context(), r.Method, endpoint+r.URL.RequestURI(), bytes.NewReader(b))
					if e != nil {
						http.Error(w, "request", 502)
						return
					}
					req.Header.Set("Authorization", r.Header.Get("Authorization"))
					req.Header.Set("Content-Type", "application/json")
					res, e := client.Do(req)
					if e != nil {
						http.Error(w, "upstream", 502)
						return
					}
					defer res.Body.Close()
					b, e = io.ReadAll(io.LimitReader(res.Body, milvus.ResponseLimit))
					if e != nil {
						http.Error(w, "response", 502)
						return
					}
					if strings.HasSuffix(r.URL.Path, "/rename") || strings.HasSuffix(r.URL.Path, "/drop") {
						writes.Add(1)
						observed <- bytes.Clone(b)
						if mode != "complete" {
							select {
							case <-release:
							case <-r.Context().Done():
								return
							}
						}
					}

					if strings.HasSuffix(r.URL.Path, "/databases/describe") && verifyGate.CompareAndSwap(true, false) {
						verifyStarted <- bytes.Clone(b)
						select {
						case <-verifyRelease:
						case <-r.Context().Done():
							return
						}
					}
					w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
					w.WriteHeader(res.StatusCode)
					_, _ = w.Write(b)
				}))
				defer proxy.Close()
				defer close(release)
				m := dbruntime.New()
				defer m.Close()
				dbruntime.RegisterBuiltins(m, nil)
				endpointURL, err := url.Parse(proxy.URL)
				if err != nil {
					t.Fatal(err)
				}
				endpointURL.Scheme, endpointURL.User, endpointURL.Path = "milvus", url.UserPassword("root", f.Password), "/default"
				endpointURL.RawQuery = "connect_timeout=3&request_timeout=10"
				imported, err := connections.ParseMilvusURI(endpointURL.String())
				if err != nil {
					t.Fatal(err)
				}
				profile := imported.Profile
				profile.ID, profile.Name = 172, "public Milvus runtime fixture"
				other := profile
				other.ID = 173
				if _, e := m.ConnectSession(t.Context(), other, f.Password); e != nil {
					t.Fatal(e)
				}
				first, e := m.ConnectSession(t.Context(), profile, f.Password)
				if e != nil {
					t.Fatal(e)
				}
				provider, e := m.ObjectManagement(profile.ID)
				if e != nil {
					t.Fatal(e)
				}
				object := m.Namespace(profile.ID, db).Object("collection", "source")
				if action == "drop_database" {
					object = m.Namespace(profile.ID, db).Object("database", db)
				}
				foreign := object
				foreign.ProfileID = other.ID
				if provider.SupportsObjectManagement(foreign, action) {
					t.Fatal("foreign profile supported")
				}
				if _, e = provider.ReserveObjectManagement(foreign); e == nil {
					t.Fatal("foreign profile reserved")
				}
				lease, e := provider.ReserveObjectManagement(object)
				if e != nil {
					t.Fatal(e)
				}
				defer lease.Close()
				if lease.Generation() != first.Generation() || lease.Generation() == 1 {
					t.Fatal("raw generation exposed")
				}
				destination := ""
				if action == "rename_collection" {
					destination = "renamed"
				}
				observation, e := lease.Read(t.Context(), destination)
				if e != nil {
					t.Fatal(e)
				}
				snapshot := observation.Snapshot()
				saved := snapshot.Clone()
				snapshot.Reads[0].Body[0] = '!'
				snapshot.Collections = append(snapshot.Collections, "tampered")
				if !reflect.DeepEqual(saved, observation.Snapshot()) {
					t.Fatal("mutable observation")
				}
				draft := contract.ObjectManagementDraft{Action: action, Destination: destination}
				otherLease, e := provider.ReserveObjectManagement(object)
				if e != nil {
					t.Fatal(e)
				}
				defer otherLease.Close()
				if _, e = otherLease.Prepare(observation, draft); !errors.Is(e, contract.ErrObjectManagementChanged) {
					t.Fatal("foreign observation accepted", e)
				}
				plan, e := lease.Prepare(observation, draft)
				if e != nil {
					t.Fatal(e)
				}
				preview := plan.Preview()
				savedPreview := preview.Clone()
				preview.Request.Body[0] = '!'
				preview.Before.Reads[0].Body[0] = '!'
				if !reflect.DeepEqual(savedPreview, plan.Preview()) || plan.Preview().Generation != first.Generation() {
					t.Fatal("mutable or private preview")
				}
				confirmation := contract.ObjectManagementConfirmation{Name: object.Name, AcceptNonAtomicName: true}
				if _, e = otherLease.Submit(t.Context(), plan, confirmation); !errors.Is(e, contract.ErrObjectManagementChanged) {
					t.Fatal("foreign plan accepted", e)
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				type completion struct {
					result contract.ObjectManagementResult
					err    error
				}
				done := make(chan completion, 1)
				go func() { r, e := lease.Submit(ctx, plan, confirmation); done <- completion{r, e} }()
				var nativeReceipt []byte
				select {
				case nativeReceipt = <-observed:
				case <-time.After(20 * time.Second):
					t.Fatal("native mutation not observed")
				}
				var ack struct{ Code int }
				if json.Unmarshal(nativeReceipt, &ack) != nil || ack.Code != 0 {
					t.Fatalf("native mutation failed: %s", nativeReceipt)
				}
				var replacement contract.Session
				e = nil
				switch mode {
				case "replace":
					replacement, e = m.ConnectSession(t.Context(), profile, f.Password)
				case "cancel":
					cancel()
				case "disconnect":
					e = m.Disconnect(profile.ID)
				case "close":
					e = lease.Close()
				}
				if e != nil {
					t.Fatal(e)
				}
				var result contract.ObjectManagementResult
				select {
				case c := <-done:
					result = c.result
					e = c.err
				case <-time.After(15 * time.Second):
					t.Fatal("original executor did not settle")
				}
				if result.Preview.Generation != first.Generation() || result.Preview.Object != object || !result.Receipt.Submitted {
					t.Fatal("original identity lost", result, e)
				}
				expected := "completed"
				if mode != "complete" {
					expected = "unknown"
				}
				if result.State != expected || result.ReceiptConfirmed != (mode == "complete") {
					t.Fatal("receipt state", result.State, e)
				}
				if mode == "complete" && e != nil || mode != "complete" && e == nil {
					t.Fatal("original error", e)
				}
				if (mode == "replace" || mode == "disconnect" || mode == "close") && !errors.Is(e, contract.ErrRevoked) {
					t.Fatal("missing original revocation", e)
				}
				retained, e := lease.Verify(t.Context())
				if mode == "complete" || mode == "cancel" {
					if e != nil || !retained.HasVerification || !retained.Matched || retained.State != expected {
						t.Fatal("readback altered original state", retained, e)
					}
				} else if !errors.Is(e, contract.ErrRevoked) {
					t.Fatal("old verification reached replacement", e)
				}
				if mode != "close" && !reflect.DeepEqual(result.Receipt, retained.Receipt) {
					t.Fatal("original receipt replaced")
				}
				retainedEvidence := retained.Clone()
				if mode != "close" {
					mutated := retained
					if len(mutated.Receipt.Body) > 0 {
						mutated.Receipt.Body[0] = '!'
					}
					mutated.Preview.Request.Body[0] = '!'
					again, _ := lease.Verify(t.Context())
					if !reflect.DeepEqual(result.Receipt, again.Receipt) || !reflect.DeepEqual(result.Preview, again.Preview) {
						t.Fatal("mutable retained receipt")
					}
				}
				if _, e = lease.Submit(t.Context(), plan, confirmation); e == nil {
					t.Fatal("replayed")
				}
				if writes.Load() != 1 {
					t.Fatal("more than one original mutation")
				}
				if mode == "replace" {
					if replacement.Generation() <= first.Generation() {
						t.Fatal("replacement generation")
					}
					if _, e = lease.Read(t.Context(), destination); !errors.Is(e, contract.ErrRevoked) {
						t.Fatal("old read reached replacement", e)
					}
					lease.Close()
					first.Close()
					if m.Generation(profile.ID) != replacement.Generation() {
						t.Fatal("old cleanup closed replacement")
					}
				}
				// Independent HTTPS reads bypass both adapter and publication wrapper.
				var readback json.RawMessage
				if action == "drop_database" {
					readback = native(t, "databases/list", map[string]any{})
					var v struct{ Data []string }
					if json.Unmarshal(readback, &v) != nil {
						t.Fatal("readback")
					}
					for _, name := range v.Data {
						if name == db {
							t.Fatal("database survived")
						}
					}
				} else {
					readback = native(t, "collections/list", map[string]any{"dbName": db})
					var v struct{ Data []string }
					if json.Unmarshal(readback, &v) != nil {
						t.Fatal("readback")
					}
					expectedCount := 0
					if action == "rename_collection" {
						expectedCount = 1
					}
					if len(v.Data) != expectedCount || expectedCount == 1 && v.Data[0] != "renamed" {
						t.Fatal("unexpected native objects", v.Data)
					}
				}
				evidence := map[string]any{"result": result, "retained": retainedEvidence, "native_original_response": json.RawMessage(nativeReceipt), "independent_readback": readback, "writes": writes.Load(), "public_generation": first.Generation(), "internal_profile_carrier": false, "public_provider": true}

				if os.Getenv("NYADB_MILVUS_MANAGEMENT_RECOVERY_IT") == "1" {
					if result.Recovery == nil {
						t.Fatal("missing public recovery evidence")
					}
					current, err := m.ConnectSession(t.Context(), profile, f.Password)
					if err != nil {
						t.Fatal(err)
					}
					p, err := m.ObjectManagement(profile.ID)
					if err != nil {
						t.Fatal(err)
					}
					before := calls.Load()
					v, err := p.(contract.ObjectManagementRecoveryProvider).RecoverObjectManagement(result.Recovery)
					if err != nil {
						t.Fatal(err)
					}
					defer v.Close()
					if calls.Load() != before || v.Generation() != current.Generation() || v.Generation() <= result.Preview.Generation {
						t.Fatal("recovery I/O or generation")
					}
					original := result.Clone()
					verification, err := v.Verify(t.Context())
					if err != nil || !verification.Matched || verification.Generation != current.Generation() || verification.Snapshot.Object != object {
						t.Fatal("public read-only verification", err)
					}
					if !reflect.DeepEqual(result, original) || writes.Load() != 1 {
						t.Fatal("original changed or replayed")
					}
					if _, err = m.ConnectSession(t.Context(), other, f.Password); err != nil {
						t.Fatal(err)
					}
					foreignProvider, err := m.ObjectManagement(other.ID)
					if err != nil {
						t.Fatal(err)
					}
					before = calls.Load()
					if _, err = foreignProvider.(contract.ObjectManagementRecoveryProvider).RecoverObjectManagement(result.Recovery); !errors.Is(err, contract.ErrRevoked) {
						t.Fatal("foreign recovery", err)
					}
					if calls.Load() != before {
						t.Fatal("foreign recovery I/O")
					}
					// Hold a real response from the original verifier while the runtime
					// publishes another session. The late read cannot publish its data.
					verifyGate.Store(true)
					type lateVerification struct {
						result contract.ObjectManagementVerification
						err    error
					}
					late := make(chan lateVerification, 1)
					go func() { r, e := v.Verify(t.Context()); late <- lateVerification{r, e} }()
					var nativeVerification json.RawMessage
					select {
					case nativeVerification = <-verifyStarted:
					case <-time.After(10 * time.Second):
						t.Fatal("native verifier did not reach gate")
					}
					if _, err = m.ConnectSession(t.Context(), profile, f.Password); err != nil {
						t.Fatal(err)
					}
					select {
					case stopped := <-late:
						if !errors.Is(stopped.err, contract.ErrRevoked) || stopped.result.Snapshot.Object.ProfileID != 0 {
							t.Fatal("late verifier published after replacement", stopped.err)
						}
					case <-time.After(10 * time.Second):
						t.Fatal("original verifier executor did not acknowledge replacement")
					}
					before = calls.Load()
					if _, err = v.Verify(t.Context()); !errors.Is(err, contract.ErrRevoked) {
						t.Fatal("old verifier reached new session", err)
					}
					if calls.Load() != before {
						t.Fatal("revoked verifier I/O")
					}
					evidence["recovery"] = map[string]any{"verification": verification, "original_generation": result.Preview.Generation, "current_generation": current.Generation(), "recovery_requests": 0, "writes": writes.Load(), "original_unchanged": true, "foreign_rejected": true, "revoked_verifier_no_io": true, "late_verifier_discarded": true, "native_verifier_response": nativeVerification}
				}
				b, e := json.MarshalIndent(evidence, "", "  ")
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(filepath.Join(f.Evidence, "management172-runtime-"+action+"-"+mode+".json"), b, 0600); e != nil {
					t.Fatal(e)
				}
			})
		}
	}
}
