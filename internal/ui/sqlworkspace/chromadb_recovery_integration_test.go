package sqlworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/chromadb"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestChromaNativeWorkspaceParkedDisconnectOriginalEvidenceAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_CHROMA_IT") != "1" {
		t.Skip("requires owned native ChromaDB fixture")
	}
	directory, secret := os.Getenv("NYADB_CHROMA_EVIDENCE"), os.Getenv("NYADB_CHROMA_TOKEN")
	cfg := connections.ChromaConfig{Endpoint: os.Getenv("NYADB_CHROMA_FAULT_ENDPOINT"), Auth: "token"}
	direct := cfg
	direct.Endpoint = os.Getenv("NYADB_CHROMA_ENDPOINT")
	if directory == "" || secret == "" || cfg.Endpoint == "" || direct.Endpoint == "" {
		t.Fatal("incomplete fixture")
	}
	ctx := context.Background()
	admin, e := chromadb.Open(ctx, direct, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	const prefix = "/api/v2/tenants/default_tenant/databases/default_database/collections"
	if _, e = admin.Do(ctx, chromadb.Request{Method: "POST", Path: prefix, Body: []byte(`{"name":"native125-ui"}`)}); e != nil {
		t.Fatal(e)
	}
	original, _, e := admin.Collection(ctx, "native125-ui")
	if e != nil {
		t.Fatal(e)
	}
	open := func(id int64, target connections.ChromaConfig) *chromadb.Session {
		t.Helper()
		s, e := chromadb.OpenScopedSession(ctx, id, target, secret)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	current := open(125, cfg)
	runtime := EngineRuntime(func(id int64) (contract.Session, error) {
		if current == nil || id != current.ProfileID() || !current.Alive() {
			return nil, contract.ErrRevoked
		}
		return current, nil
	})
	active := true
	s := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, QueryDialect: func(int64) string { return "chromadb" }, Active: func(*Document) bool { return active }, Namespace: func(int64, string) contract.NamespaceRef { return current.Namespace("default_database") }})
	defer s.CloseAll()
	path := prefix + "/" + original.ID
	source := "POST " + path + "/add\n" + `{"ids":["fault125-disconnect"],"embeddings":[[1,0]],"documents":["original125 中文"],"metadatas":[{"big":9007199254740993}]}`
	d := s.Open(12501, source, 125, "default_database", false)
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(40 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume()
			time.Sleep(time.Millisecond)
		}
		s.Consume()
		if !done() {
			t.Fatal("original workspace did not settle", d.Error())
		}
	}
	s.Prepare(d)
	wait(func() bool { return !d.Preparing() })
	if d.Error() != "" || !d.restRequests() {
		t.Fatal("native Chroma request editor not prepared", d.Error())
	}
	s.Run(nil, d)
	until := time.Now().Add(30 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(directory, "fault125-disconnect.json")); e == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("native server did not acknowledge original write")
		}
		time.Sleep(time.Millisecond)
	}
	unsent := "POST " + path + "/add\n" + `{"ids":["must-not-replay125"],"embeddings":[[0,1]]}`
	d.Editor.Buffer.Set(unsent)
	active = false
	s.DisconnectProfile(125)
	if !d.Loading() || !d.NeedsRecovery() || !d.CancelRequested() {
		t.Fatal("disconnect settled before original executor")
	}
	if e = current.Close(); e != nil {
		t.Fatal(e)
	}
	current = open(125, cfg)
	until = time.Now().Add(10 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if len(d.results) != 1 {
		t.Fatal("original completion not buffered")
	}
	s.Consume()
	s.Recover(d)
	if !d.Loading() || !d.NeedsRecovery() || d.Result() != nil {
		t.Fatal("parked original completion consumed/replayed")
	}
	active = true
	wait(func() bool { return !d.Loading() })
	if d.Result() == nil || d.Result().Recovery == nil || d.queryRecovery == nil || d.ProfileID() != 0 || d.RecoveryProfile() != 125 || d.Editor.Buffer.String() != unsent || len(d.Result().Steps) != 1 || d.Result().Steps[0].State != "uncertain" {
		t.Fatal("disconnect discarded original completion", d.Error())
	}
	originalReceipt := d.Result().NativeJSON
	evidence := d.queryRecovery
	if evidence.QueryRecoveryScope() != originalNamespace(125) || evidence.QueryRecoveryDocument() != 12501 || !evidence.QueryRecoveryBlocksWrites() {
		t.Fatal("recovery identity lost")
	}
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(); s.View(c, d); s.Modals(c) }, 1280, 800)
	capture := func(stage string) {
		t.Helper()
		for _, language := range []string{"en", "zh-Hans"} {
			locale = language
			tt.Frame()
			if tt.HasText("EXPLAIN") || tt.HasText("格式化 SQL") {
				t.Fatal("SQL controls on native request")
			}
			if e := tt.Click(locales.Text("原始执行回执")); e != nil {
				t.Fatal(e)
			}
			if s.nativeReceipt == nil || s.nativeReceipt.json != d.Result().NativeJSON {
				t.Fatal("receipt viewer substituted evidence")
			}
			if e := tt.Click(locales.Text("关闭")); e != nil {
				t.Fatal(e)
			}
			tt.Frame()
			file, e := os.Create(filepath.Join(directory, language+"-chromadb-recovery125-"+stage+".png"))
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(file, tt.Image())
			file.Close()
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	capture("uncertain")
	// Reject another document, another original profile and a different endpoint.
	for _, target := range []struct {
		id     int64
		doc    uint64
		config connections.ChromaConfig
	}{{125, 12502, cfg}, {126, 12501, cfg}, {125, 12501, direct}} {
		session := open(target.id, target.config)
		lease, e := session.ReserveQuery(target.doc)
		if e != nil {
			t.Fatal(e)
		}
		if e = lease.(contract.QueryRecoveryLease).RestoreQueryRecovery(evidence); !errors.Is(e, chromadb.ErrInvalid) {
			t.Fatal("foreign evidence accepted", e)
		}
		lease.Release()
		session.Close()
	}
	// Explicit reconnection to a changed endpoint must remain a recovery error.
	current.Close()
	current = open(125, direct)
	s.Recover(d)
	if !d.NeedsRecovery() || d.lease != nil || d.Editor.Buffer.String() != unsent || d.Result().NativeJSON != originalReceipt {
		t.Fatal("changed endpoint accepted recovery", d.Error())
	}
	current.Close()
	current = open(125, cfg)
	s.Recover(d)
	wait(func() bool { return !d.Preparing() })
	if d.NeedsRecovery() || d.Error() != "" || d.Result().NativeJSON != originalReceipt || d.Editor.Buffer.String() != unsent {
		t.Fatal("explicit original recovery replayed or lost evidence", d.Error())
	}
	capture("recovered")
	read := "POST " + path + "/get\n" + `{"include":["documents","metadatas","embeddings"]}`
	d.Editor.Buffer.Set(read)
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if d.Error() != "" || d.Result() == nil || len(d.Result().Sets) != 2 || len(d.Result().Sets[0].Rows) != 1 || d.Result().Sets[0].Rows[0][0].Text != "fault125-disconnect" || !strings.Contains(d.Result().Sets[0].Rows[0][2].Text, "9007199254740993") || d.queryRecovery != evidence || sqlOutcomeNotice(*d.Result()) == "" {
		t.Fatal("new read replaced original uncertainty", d.Error())
	}
	afterRead := d.Result().NativeJSON
	capture("read")
	if !strings.Contains(sqlResultSummary(d), sqlOutcomeNotice(*d.Result())) {
		t.Fatal("later read hid original write uncertainty")
	}
	d.Editor.Buffer.Set("POST " + path + "/add\n{broken")
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if d.Error() == "" || d.Result() == nil || d.Result().NativeJSON != afterRead || d.queryRecovery != evidence {
		t.Fatal("invalid later request discarded original receipt")
	}
	d.Editor.Buffer.Set(unsent)
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if !errors.Is(d.queryError, chromadb.ErrWriteUnknown) || d.Result() == nil || d.Result().NativeJSON == "" || d.Result().Steps[0].State != "not_started" || d.queryRecovery != evidence {
		t.Fatal("unknown document accepted subsequent write or lost receipt", d.Error())
	}
	capture("blocked")
	rows, e := admin.Records(ctx, original, "get", json.RawMessage(`{"include":["documents","metadatas"]}`))
	if e != nil {
		t.Fatal(e)
	}
	var records struct {
		IDs []string `json:"ids"`
	}
	if json.Unmarshal(rows.Body, &records) != nil || len(records.IDs) != 1 || records.IDs[0] != "fault125-disconnect" {
		t.Fatal("recovery or blocked write reached server")
	}
	final := d.Result().NativeJSON
	s.Close(d)
	if d.queryRecovery != nil || d.Editor != nil || d.result != nil {
		t.Fatal("close retained private document caches")
	}
	report := map[string]any{"native_desktop": false, "original_collection": original, "original_receipt": json.RawMessage(originalReceipt), "after_read": json.RawMessage(afterRead), "blocked_receipt": json.RawMessage(final), "parked_completion_preserved": true, "new_session_restores_original_unknown": true, "foreign_profile_document_endpoint_rejected": true, "explicit_recovery_no_replay": true, "later_read_keeps_unknown": true, "further_write_not_submitted": true, "close_releases_private_caches": true}
	raw, e := json.MarshalIndent(report, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(directory, "native125-workspace.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func originalNamespace(profile int64) contract.NamespaceRef {
	return contract.NamespaceRef{ProfileID: profile, Catalog: "default_tenant", Schema: "default_database"}
}
