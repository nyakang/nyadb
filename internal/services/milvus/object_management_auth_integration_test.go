package milvus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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
				if mutation {
					writes.Add(1)
					// Revoke this actual principal only after the original lease's last read.
					// The database, not this gateway, must reject the captured mutation.
					before, readErr := managementReadPermission(r.Context(), client, target.Endpoint, r.Header.Get("Authorization"))
					permissionReads = append(permissionReads, before)
					if _, nativeErr := envelope(before.Body); readErr != nil || nativeErr != nil || before.Status != http.StatusOK {
						http.Error(w, "native permission baseline failed", 502)
						return
					}
					revoked, e = admin.Do(r.Context(), request("users/revoke_role", map[string]any{"userName": user, "roleName": "admin"}))
					if e != nil {
						http.Error(w, "native revocation failed", 502)
						return
					}
					// Native role revocation propagates asynchronously. Wait only
					// through read-only authorization probes, never repeated drops.
					ready := false
					deadline := time.Now().Add(5 * time.Second)
					for attempts := 0; attempts < 128 && time.Now().Before(deadline); attempts++ {
						probe, probeErr := managementReadPermission(r.Context(), client, target.Endpoint, r.Header.Get("Authorization"))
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
						case <-r.Context().Done():
							return
						case <-time.After(20 * time.Millisecond):
						}
					}
					if !ready {
						http.Error(w, "native permission did not propagate", 502)
						return
					}
				}
				req, e := http.NewRequestWithContext(r.Context(), r.Method, target.Endpoint+r.URL.RequestURI(), bytes.NewReader(input))
				if e != nil {
					http.Error(w, "request", 502)
					return
				}
				req.Header.Set("Authorization", r.Header.Get("Authorization"))
				req.Header.Set("Content-Type", "application/json")
				response, e := client.Do(req)
				if e != nil {
					http.Error(w, "upstream", 502)
					return
				}
				defer response.Body.Close()
				body, e := io.ReadAll(io.LimitReader(response.Body, ResponseLimit))
				if e != nil {
					http.Error(w, "native reply", 502)
					return
				}
				if mutation {
					observed <- original{bytes.Clone(body), revoked, permissionReads}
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
			named.RequestTimeoutSeconds = 15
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
			var business *BusinessError
			if !errors.As(e, &business) || result.State != "rejected" || result.ReceiptConfirmed || !result.Receipt.ResponseComplete {
				t.Fatal("native permission rejection lost", result.State, e)
			}
			var captured original
			select {
			case captured = <-observed:
			case <-time.After(10 * time.Second):
				t.Fatal("native rejection not observed")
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
			deploymentEvidence(t, f, "management172-permission-"+mode, map[string]any{"result": result, "verification": verified, "native_rejection": json.RawMessage(captured.body), "native_revocation": captured.revocation, "permission_readiness": captured.permissionReads, "grant_readiness": grantReadiness, "independent_readback": json.RawMessage(body), "verified_chains": len(res.TLS.VerifiedChains), "writes": writes.Load(), "no_replay": true})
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
