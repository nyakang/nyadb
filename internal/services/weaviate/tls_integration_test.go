package weaviate

import (
	"context"
	"errors"
	"fmt"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func nativeTLSConfig(t *testing.T, mtls bool) connections.WeaviateConfig {
	cfg, _ := nativeConfig(t)
	cfg.Endpoint = os.Getenv("NYADB_WEAVIATE_TLS_ENDPOINT")
	cfg.CAFile = os.Getenv("NYADB_WEAVIATE_TLS_CA")
	cfg.TLSMode = "verify-full"
	if mtls {
		cfg.Endpoint = os.Getenv("NYADB_WEAVIATE_MTLS_ENDPOINT")
		cfg.ClientCertFile = os.Getenv("NYADB_WEAVIATE_TLS_CLIENT_CERT")
		cfg.ClientKeyFile = os.Getenv("NYADB_WEAVIATE_TLS_CLIENT_KEY")
	}
	return cfg
}
func tlsClient(t *testing.T, cfg connections.WeaviateConfig) *Client {
	t.Helper()
	_, secret := nativeConfig(t)
	c, e := Open(context.Background(), cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(c.Close)
	return c
}
func TestWeaviateNativeTLSAndMutualTLSAuthentication(t *testing.T) {
	cfg := nativeTLSConfig(t, false)
	_, secret := nativeConfig(t)
	for _, mode := range []string{"wrong-ca", "wrong-name", "default-roots", "wrong-token"} {
		bad := cfg
		credential := secret
		switch mode {
		case "wrong-ca":
			bad.CAFile = os.Getenv("NYADB_WEAVIATE_TLS_WRONG_CA")
		case "wrong-name":
			bad.ServerName = "wrong.invalid"
		case "default-roots":
			bad.CAFile = ""
		case "wrong-token":
			credential = "wrong-token"
		}
		c, e := Open(context.Background(), bad, credential)
		if e == nil || c != nil {
			t.Fatal("unverified native TLS", mode, e)
		}
	}
	for _, mode := range []string{"no-client", "wrong-client"} {
		bad := nativeTLSConfig(t, true)
		if mode == "no-client" {
			bad.ClientCertFile = ""
			bad.ClientKeyFile = ""
		} else {
			bad.ClientCertFile = os.Getenv("NYADB_WEAVIATE_TLS_WRONG_CLIENT_CERT")
			bad.ClientKeyFile = os.Getenv("NYADB_WEAVIATE_TLS_WRONG_CLIENT_KEY")
		}
		c, e := Open(context.Background(), bad, secret)
		if e == nil || c != nil {
			t.Fatal("native mTLS client bypass", mode, e)
		}
	}
	unchecked := cfg
	unchecked.TLSMode = "require"
	unchecked.CAFile = ""
	unverified := tlsClient(t, unchecked)
	if unverified.Version() != os.Getenv("NYADB_WEAVIATE_VERSION") {
		t.Fatal(unverified.Version())
	}
	named := cfg
	named.ServerName = "native133.local"
	tlsClient(t, named)
	var receipts []Receipt
	for i, mode := range []string{"TLS", "MTLS"} {
		client := tlsClient(t, nativeTLSConfig(t, mode == "MTLS"))
		class := mode + "Objects"
		createClass(t, client, class, nil)
		text := "native TLS 中文"
		if mode == "MTLS" {
			text = "native mTLS 中文"
		}
		nativeDo(t, client, "POST", "/v1/objects", map[string]any{"class": class, "id": fmt.Sprintf("00000000-0000-4000-8000-%012d", 600+i), "properties": map[string]any{"text": text}, "vector": []int{1, 2, 3}})
		read, e := client.Objects(context.Background(), class, "", 0, 100)
		if e != nil || len(projectedMap(t, read)) != 1 {
			t.Fatal(e)
		}
		receipts = append(receipts, read)
		gql := nativeDo(t, client, "POST", "/v1/graphql", map[string]any{"query": "{ Get { " + class + " { text _additional { id vector } } } }"})
		if len(projectedMap(t, gql)) != 1 {
			t.Fatal("native TLS GraphQL missing")
		}
	}
	evidence(t, "native133-tls.json", map[string]any{"native_tls": true, "native_mtls": true, "wrong_ca_name_token_rejected": true, "native_client_cert_required": true, "require_explicit": true, "receipts": receipts})
}
func TestWeaviateNativeTLSCapturedPolicyAndRecovery(t *testing.T) {
	// An original mTLS session also owns captured client certificate/key bytes.
	mtls := nativeTLSConfig(t, true)
	certDir := t.TempDir()
	for _, field := range []*string{&mtls.CAFile, &mtls.ClientCertFile, &mtls.ClientKeyFile} {
		raw, e := os.ReadFile(*field)
		if e != nil {
			t.Fatal(e)
		}
		path := filepath.Join(certDir, filepath.Base(*field))
		if e = os.WriteFile(path, raw, 0600); e != nil {
			t.Fatal(e)
		}
		*field = path
	}
	mtlsSession := nativeSession(t, 1330, mtls)
	if e := os.RemoveAll(certDir); e != nil {
		t.Fatal(e)
	}
	mtlsLease := nativeLease(t, mtlsSession, 1)
	if e := mtlsLease.Preconnect(context.Background()); e != nil {
		t.Fatal("captured mTLS certificates reloaded", e)
	}
	if _, e := mtlsLease.Execute(context.Background(), "", "GET /v1/meta"); e != nil {
		t.Fatal(e)
	}
	cfg := nativeTLSConfig(t, false)
	originalCA, e := os.ReadFile(cfg.CAFile)
	if e != nil {
		t.Fatal(e)
	}
	local := filepath.Join(t.TempDir(), "ca.pem")
	if e = os.WriteFile(local, originalCA, 0600); e != nil {
		t.Fatal(e)
	}
	cfg.CAFile = local
	s := nativeSession(t, 1331, cfg)
	if e = os.Remove(local); e != nil {
		t.Fatal(e)
	}
	l := nativeLease(t, s, 1)
	if e = l.Preconnect(context.Background()); e != nil {
		t.Fatal("session reloaded removed certificate", e)
	}
	source := "POST /v1/objects\n" + `{"class":"TLSObjects","id":"invalid-id","properties":{},"vector":[1,2,3]}`
	original, e := l.Execute(context.Background(), "", source)
	if !errors.Is(e, contract.ErrSQLSessionLost) || original.Recovery == nil {
		t.Fatal(e)
	}
	s.Close()
	changed := nativeTLSConfig(t, false)
	changed.TLSMode = "require"
	changed.CAFile = ""
	unsafeSession := nativeSession(t, 1331, changed)
	unsafeLease := nativeLease(t, unsafeSession, 1)
	if e = unsafeLease.(contract.QueryRecoveryLease).RestoreQueryRecovery(original.Recovery); !errors.Is(e, ErrInvalid) {
		t.Fatal("changed TLS policy accepted", e)
	}
	fresh := nativeSession(t, 1331, nativeTLSConfig(t, false))
	restored := nativeLease(t, fresh, 1)
	if e = restored.(contract.QueryRecoveryLease).RestoreQueryRecovery(original.Recovery); e != nil {
		t.Fatal("same certificate bytes at different path rejected", e)
	}
	read, e := restored.Execute(context.Background(), "", "GET /v1/meta")
	if e != nil || read.Recovery == nil {
		t.Fatal(e)
	}
	blocked, e := restored.Execute(context.Background(), "", source)
	if !errors.Is(e, ErrWriteUnknown) || resultReceipt(t, blocked).Current.Submitted {
		t.Fatal(e)
	}
	evidence(t, "native133-policy.json", map[string]any{"original": original, "read": read, "blocked": blocked, "captured_certificate_bytes": true, "captured_client_certificate_bytes": true, "policy_change_rejected": true, "same_policy_restored_without_replay": true})
}
func TestWeaviateNativeTLSOriginalCancellationAndClose(t *testing.T) {
	direct := tlsClient(t, nativeTLSConfig(t, false))
	createClass(t, direct, "TLSFaultObjects", nil)
	for i, mode := range []string{"loss", "cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			cfg := nativeTLSConfig(t, false)
			cfg.Endpoint = os.Getenv("NYADB_WEAVIATE_TLS_FAULT_ENDPOINT")
			s := nativeSession(t, int64(1332+i), cfg)
			l := nativeLease(t, s, 1)
			source := nativeSource(t, "POST", "/v1/objects", map[string]any{"class": "TLSFaultObjects", "id": fmt.Sprintf("00000000-0000-4000-8000-%012d", 700+i), "properties": map[string]any{"text": "fault133-" + mode}, "vector": []int{1, 2, 3}})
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
				if _, e := os.Stat(filepath.Join(os.Getenv("NYADB_WEAVIATE_EVIDENCE"), "fault133-"+mode+".json")); e == nil {
					break
				}
				if time.Now().After(until) {
					t.Fatal("native TLS write not acknowledged")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if mode == "cancel" {
				cancel()
			}
			if mode == "close" {
				s.Close()
			}
			var result execution
			select {
			case result = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("original TLS executor did not return")
			}
			if !errors.Is(result.err, contract.ErrSQLSessionLost) || result.result.Recovery == nil || result.result.Steps[0].State != "uncertain" {
				t.Fatal(result.err, result.result)
			}
			s.Close()
			recovered := nativeSession(t, int64(1332+i), cfg)
			replacement := nativeLease(t, recovered, 1)
			if e := replacement.(contract.QueryRecoveryLease).RestoreQueryRecovery(result.result.Recovery); e != nil {
				t.Fatal(e)
			}
			read, e := replacement.Execute(context.Background(), "", "GET /v1/meta")
			if e != nil || read.Recovery == nil {
				t.Fatal(e)
			}
			blocked, e := replacement.Execute(context.Background(), "", source)
			if !errors.Is(e, ErrWriteUnknown) || resultReceipt(t, blocked).Current.Submitted {
				t.Fatal(e)
			}
			evidence(t, "native133-"+mode+".json", map[string]any{"original": result.result, "read": read, "blocked": blocked, "original_executor_returned": true, "no_replay": true})
		})
	}
}
