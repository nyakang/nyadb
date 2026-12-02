package chromadb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func nativeTLSConfig(t *testing.T, kind string) (connections.ChromaConfig, string, string) {
	t.Helper()
	cfg, secret, dir := nativeConfig(t, false)
	cfg.Endpoint = os.Getenv("NYADB_CHROMA_" + kind + "_ENDPOINT")
	cfg.CAFile = os.Getenv("NYADB_CHROMA_TLS_CA")
	cfg.ServerName = "native128.local"
	if cfg.Endpoint == "" || cfg.CAFile == "" {
		t.Fatal("incomplete original TLS fixture")
	}
	if kind == "MTLS" {
		cfg.ClientCertFile = os.Getenv("NYADB_CHROMA_TLS_CLIENT_CERT")
		cfg.ClientKeyFile = os.Getenv("NYADB_CHROMA_TLS_CLIENT_KEY")
	}
	return cfg, secret, dir
}
func TestChromaNativeTLSOriginalWorkloadTrustAndClientCertificates(t *testing.T) {
	cfg, secret, dir := nativeTLSConfig(t, "TLS")
	for _, mode := range []string{"unknown-ca", "wrong-name", "wrong-ca"} {
		bad := cfg
		switch mode {
		case "unknown-ca":
			bad.CAFile = ""
		case "wrong-name":
			bad.ServerName = "another128.local"
		case "wrong-ca":
			bad.CAFile = os.Getenv("NYADB_CHROMA_TLS_WRONG_CA")
		}
		c, e := Open(context.Background(), bad, secret)
		if c != nil {
			c.Close()
		}
		if !errors.Is(e, ErrTLSVerification) {
			t.Fatal("invalid TLS trust did not fail explicitly", mode, e)
		}
	}
	c := nativeOpen(t, cfg, secret)
	collection := nativeCollection(t, c, "native128-tls")
	nativeDo(t, c, "POST", c.collectionsPath()+"/"+collection.ID+"/add", `{"ids":["tls-original"],"embeddings":[[1,0]],"documents":["original TLS 中文"],"metadatas":[{"big":9007199254740993}]}`)
	encrypted := cfg
	encrypted.CAFile, encrypted.ServerName, encrypted.TLSMode = "", "", "require"
	explicit := nativeOpen(t, encrypted, secret)
	if explicit.Version() != c.Version() {
		t.Fatal("explicit encrypted-only target changed")
	}
	badCredential, e := Open(context.Background(), cfg, "wrong-token128")
	if badCredential != nil {
		badCredential.Close()
	}
	if os.Getenv("NYADB_CHROMA_AUTH_ENFORCED") == "1" && e == nil {
		t.Fatal("TLS bypassed native auth")
	}
	// Capture CA bytes once for the original session, then replace the file.
	ca, e := os.ReadFile(cfg.CAFile)
	if e != nil {
		t.Fatal(e)
	}
	fixed := cfg
	fixed.CAFile = filepath.Join(t.TempDir(), "original-ca.pem")
	if e = os.WriteFile(fixed.CAFile, ca, 0600); e != nil {
		t.Fatal(e)
	}
	s := nativeSession(t, fixed, secret)
	if e = os.WriteFile(fixed.CAFile, []byte("replacement invalid CA"), 0600); e != nil {
		t.Fatal(e)
	}
	object := s.namespace().Object("collection", collection.ID)
	l := nativeDataLease(t, s, object)
	page := nativeDataPage(t, l, 0, 10, "")
	if len(page.Rows) != 1 || page.Rows[0][1].Text != "original TLS 中文" || !strings.Contains(page.Rows[0][2].Text, "9007199254740993") {
		t.Fatal("captured TLS session reread changed trust or values")
	}
	var full bytes.Buffer
	if e = l.jsonl(context.Background(), object, &full); e != nil || !bytes.Contains(full.Bytes(), []byte("9007199254740993")) {
		t.Fatal("captured TLS export failed", e)
	}
	if reopened, e := OpenScopedSession(context.Background(), 124, fixed, secret); e == nil {
		reopened.Close()
		t.Fatal("new session ignored invalid replacement CA")
	}
	s.Close()
	if s.tlsConfig != nil {
		t.Fatal("closed original session retained TLS material")
	}
	// This endpoint is an owned TLS gateway, not a claim of native server mTLS.
	mtls, _, _ := nativeTLSConfig(t, "MTLS")
	missing := mtls
	missing.ClientCertFile, missing.ClientKeyFile = "", ""
	missingClient, e := Open(context.Background(), missing, secret)
	if missingClient != nil {
		missingClient.Close()
	}
	if e == nil {
		t.Fatal("gateway accepted missing client certificate")
	}
	wrong := mtls
	wrong.ClientCertFile = os.Getenv("NYADB_CHROMA_TLS_WRONG_CLIENT_CERT")
	wrong.ClientKeyFile = os.Getenv("NYADB_CHROMA_TLS_WRONG_CLIENT_KEY")
	wrongClient, e := Open(context.Background(), wrong, secret)
	if wrongClient != nil {
		wrongClient.Close()
	}
	if e == nil {
		t.Fatal("gateway accepted foreign client certificate")
	}
	m := nativeOpen(t, mtls, secret)
	mc := nativeCollection(t, m, "native128-mtls")
	nativeDo(t, m, "POST", m.collectionsPath()+"/"+mc.ID+"/add", `{"ids":["mtls-original"],"embeddings":[[0,1]],"documents":["client certificate original"]}`)
	nativeEvidence(t, dir, "native128-tls.json", map[string]any{"object": object, "page": page, "export": full.String(), "version": c.Version(), "backend_kind": os.Getenv("NYADB_CHROMA_TLS_BACKEND_KIND"), "default_verification_rejected_unknown_CA": true, "wrong_name_rejected": true, "wrong_CA_rejected": true, "explicit_encrypted_only": true, "session_keeps_original_trust": true, "new_session_reloads_files": true, "mtls_gateway_missing_and_foreign_cert_rejected": true, "mtls_collection": mc, "native_token_enforced": os.Getenv("NYADB_CHROMA_AUTH_ENFORCED") == "1"})
}

func TestChromaNativeTLSOriginalUnknownRecoveryKeepsTrustPolicy(t *testing.T) {
	cfg, secret, dir := nativeTLSConfig(t, "TLS_FAULT")
	c := nativeOpen(t, cfg, secret)
	collection := nativeCollection(t, c, "native128-unknown")
	s := nativeSession(t, cfg, secret)
	lease := nativeQueryLease(t, s, 128)
	path := c.collectionsPath() + "/" + collection.ID
	result, e := lease.Execute(context.Background(), "default_database", "POST "+path+"/add\n"+`{"ids":["fault128-loss"],"embeddings":[[1,0]],"documents":["original128 acknowledged"]}`)
	if !errors.Is(e, ErrRetired) || result.Recovery == nil {
		t.Fatal("TLS loss did not retain original outcome", e)
	}
	s.Close()
	for _, variant := range []string{"require", "server-name"} {
		changed := cfg
		if variant == "require" {
			changed.TLSMode, changed.CAFile, changed.ServerName = "require", "", ""
		} else {
			changed.ServerName = "localhost"
		}
		next := nativeSession(t, changed, secret)
		l := nativeQueryLease(t, next, 128)
		if e = l.(contract.QueryRecoveryLease).RestoreQueryRecovery(result.Recovery); !errors.Is(e, ErrInvalid) {
			t.Fatal("foreign trust policy accepted original evidence", variant, e)
		}
		l.Release()
		next.Close()
	}
	// Moving an identical CA file does not change the original trust policy.
	ca, e := os.ReadFile(cfg.CAFile)
	if e != nil {
		t.Fatal(e)
	}
	cfg.CAFile = filepath.Join(t.TempDir(), "same-original-ca.pem")
	if e = os.WriteFile(cfg.CAFile, ca, 0600); e != nil {
		t.Fatal(e)
	}
	recovered := nativeSession(t, cfg, secret)
	l := nativeQueryLease(t, recovered, 128)
	if e = l.(contract.QueryRecoveryLease).RestoreQueryRecovery(result.Recovery); e != nil {
		t.Fatal(e)
	}
	read := nativeQuery(t, l, "POST "+path+"/get\n"+`{"include":["documents"]}`)
	var before, after queryReceipt
	if json.Unmarshal([]byte(result.NativeJSON), &before) != nil || json.Unmarshal([]byte(read.NativeJSON), &after) != nil || before.Unknown == nil || after.Unknown == nil || !bytes.Equal(before.Unknown.Request.Body, after.Unknown.Request.Body) {
		t.Fatal("TLS recovery replaced original unknown receipt")
	}
	blocked, e := l.Execute(context.Background(), "default_database", "POST "+path+"/add\n"+`{"ids":["must-not-replay128"],"embeddings":[[1,0]]}`)
	if !errors.Is(e, ErrWriteUnknown) || blocked.NativeJSON == "" {
		t.Fatal("TLS recovery replayed or enabled writes", e)
	}
	nativeEvidence(t, dir, "native128-recovery.json", map[string]any{"original": before, "read": after, "policy_change_rejected": true, "identical_CA_new_path_accepted": true, "unknown_write_blocks_replay": true})
}

func TestChromaNativeTLSCancellationAndCloseWaitOriginalExecutor(t *testing.T) {
	cfg, secret, dir := nativeTLSConfig(t, "TLS_FAULT")
	admin := nativeOpen(t, cfg, secret)
	for _, mode := range []string{"cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			collection := nativeCollection(t, admin, "native128-"+mode)
			s := nativeSession(t, cfg, secret)
			l := nativeQueryLease(t, s, 1281)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type completion struct {
				result contract.SQLResult
				err    error
			}
			done := make(chan completion, 1)
			path := admin.collectionsPath() + "/" + collection.ID
			source := "POST " + path + "/add\n" + `{"ids":["fault128-` + mode + `"],"embeddings":[[1,0]],"documents":["original128 acknowledged"]}`
			go func() { r, e := l.Execute(ctx, "default_database", source); done <- completion{r, e} }()
			deadline := time.Now().Add(20 * time.Second)
			for {
				if _, e := os.Stat(filepath.Join(dir, "fault128-"+mode+".json")); e == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("original TLS commit not observed")
				}
				time.Sleep(time.Millisecond)
			}
			if mode == "cancel" {
				cancel()
			} else {
				closed := make(chan struct{})
				go func() { s.Close(); close(closed) }()
				select {
				case <-closed:
				case <-time.After(10 * time.Second):
					t.Fatal("TLS close failed to await executor")
				}
			}
			var original completion
			select {
			case original = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("original TLS executor did not settle")
			}
			if original.err == nil || original.result.Recovery == nil {
				t.Fatal("TLS cancellation lost original receipt", original.err)
			}
			s.Close()
			next := nativeSession(t, cfg, secret)
			lease := nativeQueryLease(t, next, 1281)
			if e := lease.(contract.QueryRecoveryLease).RestoreQueryRecovery(original.result.Recovery); e != nil {
				t.Fatal(e)
			}
			read := nativeQuery(t, lease, "POST "+path+"/get\n"+`{"include":["documents"]}`)
			var receipt queryReceipt
			if json.Unmarshal([]byte(read.NativeJSON), &receipt) != nil || receipt.Unknown == nil || !receipt.Unknown.WriteOutcomeUnknown {
				t.Fatal("TLS explicit recovery cleared original restriction")
			}
			if _, e := lease.Execute(context.Background(), "default_database", source); !errors.Is(e, ErrWriteUnknown) {
				t.Fatal("TLS cancelled original replayed", e)
			}
			nativeEvidence(t, dir, "native128-"+mode+".json", map[string]any{"original_executor_returned": true, "unknown": receipt.Unknown, "explicit_recovery_no_replay": true, "original_session_tls_released": s.tlsConfig == nil})
		})
	}
}
