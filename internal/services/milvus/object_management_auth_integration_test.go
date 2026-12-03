package milvus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestMilvusObjectManagementNativePermissionRejection(t *testing.T) {
	f := managementFixture(t)
	for _, target := range f.Targets {
		mode := "tls"
		if target.Mode == 2 {
			mode = "mtls"
		}
		t.Run(mode, func(t *testing.T) {
			cfg := f.config(target.Mode, target.Endpoint)
			admin := deploymentReady(t, cfg, f.Password)
			const db = "management172_permission"
			const user = "management172_operator"
			nativeCall(t, admin, "databases/create", map[string]any{"dbName": db})
			createCollection(t, admin, db, "source")
			nativeCall(t, admin, "users/create", map[string]any{"userName": user, "password": f.Password + "a"})
			nativeCall(t, admin, "users/grant_role", map[string]any{"userName": user, "roleName": "admin"})
			named := cfg
			named.Username = user
			deploymentReady(t, named, f.Password+"a")
			policy, _, e := loadTLS(cfg)
			if e != nil {
				t.Fatal(e)
			}
			transport := &http.Transport{TLSClientConfig: policy}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
			var writes atomic.Int32
			type original struct {
				body            []byte
				revocation      Receipt
				permissionReads []managementPermissionRead
				failure         string
			}
			observed := make(chan original, 1)
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				input, e := io.ReadAll(io.LimitReader(r.Body, RequestLimit))
				if e != nil {
					http.Error(w, "input", 502)
					return
				}
				mutation := strings.HasSuffix(r.URL.Path, "/collections/drop")
				var revoked Receipt
				var permissionReads []managementPermissionRead
				captured := original{}
				if mutation {
					defer func() {
						captured.revocation, captured.permissionReads = revoked, permissionReads
						observed <- captured
					}()
				}
				fail := func(reason string) {
					captured.failure = reason
					http.Error(w, reason, http.StatusBadGateway)
				}
				if mutation {
					writes.Add(1)
					// Revoke this actual principal only after the original lease's last read.
					// The database, not this gateway, must reject the captured mutation.
					before, readErr := managementReadPermission(r.Context(), client, target.Endpoint, r.Header.Get("Authorization"))
					permissionReads = append(permissionReads, before)
					if _, nativeErr := envelope(before.Body); readErr != nil || nativeErr != nil || before.Status != http.StatusOK {
						fail("native permission baseline failed")
						return
					}
					revoked, e = admin.Do(r.Context(), request("users/revoke_role", map[string]any{"userName": user, "roleName": "admin"}))
					if e != nil {
						fail("native revocation failed")
						return
					}
					// Native role revocation propagates asynchronously. Wait only
					// through read-only authorization probes, never repeated drops.
					ready := false
					// Permission invalidation is asynchronous; use the same bounded
					// readiness interval as regrant, without a probe-count shortcut.
					readyContext, stopReadiness := context.WithTimeout(r.Context(), 30*time.Second)
					defer stopReadiness()
					for readyContext.Err() == nil {
						probe, probeErr := managementReadPermission(readyContext, client, target.Endpoint, r.Header.Get("Authorization"))
						permissionReads = append(permissionReads, probe)
						var native *BusinessError
						_, nativeErr := envelope(probe.Body)
						if probeErr == nil && probe.Status == http.StatusForbidden && errors.As(nativeErr, &native) {
							ready = true
							break
						}
						if probeErr != nil {
							break
						}
						select {
						case <-readyContext.Done():
						case <-time.After(20 * time.Millisecond):
						}
					}
					if !ready {
						fail("native permission did not propagate")
						return
					}
				}
				req, e := http.NewRequestWithContext(r.Context(), r.Method, target.Endpoint+r.URL.RequestURI(), bytes.NewReader(input))
				if e != nil {
					fail("request")
					return
				}
				req.Header.Set("Authorization", r.Header.Get("Authorization"))
				req.Header.Set("Content-Type", "application/json")
				response, e := client.Do(req)
				if e != nil {
					fail("upstream")
					return
				}
				defer response.Body.Close()
				body, e := io.ReadAll(io.LimitReader(response.Body, ResponseLimit))
				if e != nil {
					fail("native reply")
					return
				}
				if mutation {
					captured.body = bytes.Clone(body)
				}
				w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
				w.WriteHeader(response.StatusCode)
				_, _ = w.Write(body)
			}))
			defer proxy.Close()
			named.Endpoint = proxy.URL
			named.TLSMode = "disable"
			named.CAFile = ""
			named.ServerName = ""
			named.ClientCertFile = ""
			named.ClientKeyFile = ""
			// This request includes bounded fixture revocation readiness followed
			// by exactly one native mutation. Production defaults are unchanged.
			named.RequestTimeoutSeconds = 45
			s := scopedSession(t, 172, named, f.Password+"a")
			lease := managementLease(t, s, s.Namespace(db).Object("table", "source"))
			// Granting the initial admin role is asynchronous too. Prepare
			// only after this original lease can read its real target.
			grantReadiness := []map[string]any{}
			var observation contract.ObjectManagementObservation
			for attempt := 0; attempt < 128; attempt++ {
				observation, e = lease.Read(t.Context(), "")
				row := map[string]any{}
				if observation != nil {
					row["snapshot"] = observation.Snapshot()
				}
				if e != nil {
					row["error"] = e.Error()
				}
				grantReadiness = append(grantReadiness, row)
				if e == nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if e != nil {
				deploymentEvidence(t, f, "management172-permission-grant-failed-"+mode, grantReadiness)
				t.Fatal("native initial role did not propagate", e)
			}
			plan, e := lease.Prepare(observation, contract.ObjectManagementDraft{Action: "drop_collection"})
			if e != nil {
				t.Fatal(e)
			}
			result, e := lease.Submit(t.Context(), plan, managementConfirm(lease))
			var captured original
			select {
			case captured = <-observed:
			case <-time.After(10 * time.Second):
				t.Fatal("native rejection not observed")
			}
			var business *BusinessError
			if !errors.As(e, &business) || result.State != "rejected" || result.ReceiptConfirmed || !result.Receipt.ResponseComplete {
				deploymentEvidence(t, f, "management173-permission-submit-failed-"+mode, map[string]any{
					"result": result, "failure": captured.failure, "revocation": captured.revocation,
					"permission_readiness": captured.permissionReads, "writes": writes.Load(),
				})
				t.Fatal("native permission rejection lost", result.State, e, captured.failure)
			}
			var envelope struct {
				Code    int
				Message string
			}
			if json.Unmarshal(captured.body, &envelope) != nil || envelope.Code == 0 || !strings.Contains(strings.ToLower(envelope.Message), "privilege") {
				t.Fatalf("not native permission rejection: %s", captured.body)
			}
			if !bytes.Equal(captured.body, result.Receipt.Body) {
				t.Fatal("original rejection altered")
			}
			verified, _ := lease.Verify(t.Context())
			if verified.State != "rejected" || !reflect.DeepEqual(result.Receipt, verified.Receipt) {
				t.Fatal("later read replaced original rejection")
			}
			if _, e = lease.Submit(t.Context(), plan, managementConfirm(lease)); !errors.Is(e, contract.ErrObjectManagementSettled) || writes.Load() != 1 {
				t.Fatal("permission rejection replayed", e)
			}
			// Independent authenticated HTTPS metadata confirms the captured incarnation
			// still exists. No mutation is retried to test permission propagation.
			input, _ := json.Marshal(map[string]any{"dbName": db, "collectionName": "source"})
			req, e := http.NewRequestWithContext(t.Context(), "POST", target.Endpoint+"/v2/vectordb/collections/describe", bytes.NewReader(input))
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
			body, e := io.ReadAll(io.LimitReader(res.Body, ResponseLimit))
			if e != nil || res.StatusCode != 200 || res.TLS == nil || len(res.TLS.VerifiedChains) == 0 {
				t.Fatal("independent TLS readback", e)
			}
			var readback struct {
				Code int
				Data struct{ CollectionID json.Number }
			}
			if json.Unmarshal(body, &readback) != nil || readback.Code != 0 || readback.Data.CollectionID.String() != result.Preview.Before.ObjectID {
				t.Fatal("original collection changed after rejected mutation")
			}

			var recoveryEvidence any
			if os.Getenv("NYADB_MILVUS_MANAGEMENT_RECOVERY_IT") == "1" {
				if result.Recovery == nil {
					t.Fatal("native403 lost recovery authority")
				}
				s.Close()
				grant, err := admin.Do(t.Context(), request("users/grant_role", map[string]any{"userName": user, "roleName": "admin"}))
				if err != nil {
					t.Fatal("actual regrant", err)
				}
				deploymentReady(t, named, f.Password+"a")
				current := scopedSession(t, 172, named, f.Password+"a")
				verifier, err := current.RecoverObjectManagement(result.Recovery)
				if err != nil {
					t.Fatal("recovery after actual regrant", err)
				}
				defer verifier.Close()
				var observed contract.ObjectManagementVerification
				reads := []map[string]any{}
				// Regranting a role may propagate more slowly than the original
				// grant under a full native workload. Bound only read-only probes
				// by the same30s readiness window used for secondary principals.
				readyContext, stopReadiness := context.WithTimeout(t.Context(), 30*time.Second)
				defer stopReadiness()
				for {
					observed, err = verifier.Verify(readyContext)
					row := map[string]any{"verification": observed}
					if err != nil {
						row["error"] = err.Error()
					}
					reads = append(reads, row)
					if err == nil || readyContext.Err() != nil {
						break
					}
					select {
					case <-readyContext.Done():
					case <-time.After(20 * time.Millisecond):
					}
				}
				if err != nil || observed.Matched || !observed.Snapshot.ObjectExists || observed.Snapshot.ObjectID != result.Preview.Before.ObjectID || writes.Load() != 1 || result.State != "rejected" {
					deploymentEvidence(t, f, "management173-permission-recovery-failed-"+mode, map[string]any{"original": result, "grant": grant, "reads": reads, "writes": writes.Load()})
					t.Fatal("native403 recovery changed outcome or replayed", err)
				}
				recoveryEvidence = map[string]any{"grant": grant, "reads": reads, "verification": observed, "writes": writes.Load(), "original_rejection_preserved": true}
			}
			deploymentEvidence(t, f, "management172-permission-"+mode, map[string]any{"result": result, "verification": verified, "native_rejection": json.RawMessage(captured.body), "native_revocation": captured.revocation, "permission_readiness": captured.permissionReads, "grant_readiness": grantReadiness, "independent_readback": json.RawMessage(body), "verified_chains": len(res.TLS.VerifiedChains), "writes": writes.Load(), "no_replay": true, "recovery": recoveryEvidence})
		})
	}
}

type managementPermissionRead struct {
	Status         int
	Body           json.RawMessage
	VerifiedChains int
}

func managementReadPermission(ctx context.Context, client *http.Client, endpoint, authorization string) (managementPermissionRead, error) {
	var result managementPermissionRead
	req, e := http.NewRequestWithContext(ctx, "POST", endpoint+"/v2/vectordb/users/list", strings.NewReader("{}"))
	if e != nil {
		return result, e
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Content-Type", "application/json")
	r, e := client.Do(req)
	if e != nil {
		return result, e
	}
	defer r.Body.Close()
	result.Status = r.StatusCode
	result.Body, e = io.ReadAll(io.LimitReader(r.Body, ResponseLimit))
	if r.TLS != nil {
		result.VerifiedChains = len(r.TLS.VerifiedChains)
	}
	if e == nil && result.VerifiedChains == 0 {
		e = ErrProtocol
	}
	return result, e
}
