package dbruntime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/weaviate"
)

// A test-only provider slot exercises actual publication/generation wrappers.
// It does not publish a Weaviate descriptor, chooser or builtin provider.
func TestWeaviateNativeRuntimeGenerationRecoveryEvidence(t *testing.T) {
	if os.Getenv("NYADB_WEAVIATE_IT") != "1" {
		t.Skip("requires owned native Weaviate fixture")
	}
	cfg := connections.WeaviateConfig{Endpoint: os.Getenv("NYADB_WEAVIATE_ENDPOINT"), Auth: "token"}
	secret := os.Getenv("NYADB_WEAVIATE_TOKEN")
	dir := os.Getenv("NYADB_WEAVIATE_EVIDENCE")
	if cfg.Endpoint == "" || secret == "" || dir == "" {
		t.Fatal("incomplete fixture")
	}
	m := New()
	defer m.Close()
	m.Register(connections.MySQL, ProviderFunc(func(ctx context.Context, p connections.Profile, secret string) (contract.Session, error) {
		s, e := weaviate.OpenScopedSession(ctx, p.ID, cfg, secret)
		if e != nil {
			return nil, e
		}
		return s, nil
	}))
	profile := connections.Profile{ID: 13210, Kind: connections.MySQL, Name: "internal Chroma fixture132", Host: "127.0.0.1", Port: 3306, Username: "fixture"}
	ctx := context.Background()
	first, e := m.ConnectSession(ctx, profile, secret)
	if e != nil {
		t.Fatal(e)
	}
	original := first.Generation()
	if m.Namespace(profile.ID, "Weaviate") != (contract.NamespaceRef{ProfileID: profile.ID}) {
		t.Fatal("runtime lost original tenant/database")
	}
	if m.Namespace(profile.ID, "foreign") != (contract.NamespaceRef{}) {
		t.Fatal("runtime accepted foreign namespace label")
	}

	provider, e := contract.Require[contract.QueryProvider](first)
	if e != nil {
		t.Fatal(e)
	}
	lease, e := provider.ReserveQuery(13210)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	source := "POST /v1/objects\n" + `{"class":"InvalidRuntimeClass","id":"not-a-uuid","properties":{},"vector":[1,0]}`
	failed, e := lease.Execute(ctx, "Weaviate", source)
	if !errors.Is(e, contract.ErrSQLSessionLost) || failed.Recovery == nil || failed.Steps[0].State != "uncertain" {
		t.Fatal("native error receipt lost", e)
	}
	if e = m.Disconnect(profile.ID); e != nil {
		t.Fatal(e)
	}
	second, e := m.ConnectSession(ctx, profile, secret)
	if e != nil || second.Generation() <= original {
		t.Fatal("public generation not advanced", e)
	}
	if _, e = lease.Replace(); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("old generation replaced current lease", e)
	}
	provider, e = contract.Require[contract.QueryProvider](second)
	if e != nil {
		t.Fatal(e)
	}
	replacement, e := provider.ReserveQuery(13210)
	if e != nil {
		t.Fatal(e)
	}
	defer replacement.Release()
	if e = replacement.(contract.QueryRecoveryLease).RestoreQueryRecovery(failed.Recovery); e != nil {
		t.Fatal(e)
	}
	if e = lease.(contract.QueryRecoveryLease).RestoreQueryRecovery(failed.Recovery); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("old public generation accepted evidence", e)
	}
	foreign, e := provider.ReserveQuery(13211)
	if e != nil {
		t.Fatal(e)
	}
	defer foreign.Release()
	if e = foreign.(contract.QueryRecoveryLease).RestoreQueryRecovery(failed.Recovery); !errors.Is(e, connections.ErrInvalid) {
		t.Fatal("foreign document evidence accepted", e)
	}
	read, e := replacement.Execute(ctx, "Weaviate", "GET /v1/meta")
	if e != nil || read.Recovery == nil {
		t.Fatal("public wrapper lost original recovery", e)
	}
	blocked, e := replacement.Execute(ctx, "Weaviate", source)
	if !errors.Is(e, weaviate.ErrWriteUnknown) || blocked.Steps[0].State != "not_started" || blocked.Recovery == nil {
		t.Fatal("new generation replayed write", e)
	}
	raw, e := json.MarshalIndent(map[string]any{"old_generation": original, "new_generation": second.Generation(), "original_receipt": json.RawMessage(failed.NativeJSON), "read_receipt": json.RawMessage(read.NativeJSON), "blocked_receipt": json.RawMessage(blocked.NativeJSON), "generation_translation_original": true, "stale_generation_rejected": true, "foreign_document_rejected": true, "explicit_recovery_no_replay": true, "test_only_provider_slot": true}, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(dir, "native132-runtime.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
