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
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/engines"
	"github.com/nyakang/nyadb/internal/services/milvus"
	"github.com/nyakang/nyadb/internal/services/queries"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestMilvusWorkspaceParkedDisconnectOriginalEvidenceAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_IT") != "1" {
		t.Skip("requires owned native Milvus fixture")
	}
	rawFixture, e := os.ReadFile(os.Getenv("NYADB_MILVUS_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct{ Endpoint, Gateway, Password, Evidence string }
	if json.Unmarshal(rawFixture, &fixture) != nil {
		t.Fatal("invalid native fixture")
	}
	directory, secret := fixture.Evidence, fixture.Password
	cfg := connections.MilvusConfig{Endpoint: fixture.Gateway + "/prefix", Username: "root", Database: "default"}
	direct := cfg
	direct.Endpoint = fixture.Endpoint
	if directory == "" || secret == "" || cfg.Endpoint == "" || direct.Endpoint == "" {
		t.Fatal("incomplete fixture")
	}
	ctx := context.Background()
	admin, e := milvus.Open(ctx, direct, secret)
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	for _, r := range []milvus.Request{
		{Method: "POST", Path: "/v2/vectordb/databases/create", Body: []byte(`{"dbName":"workspace164"}`)},
		{Method: "POST", Path: "/v2/vectordb/collections/create", Body: []byte(`{"dbName":"workspace164","collectionName":"workspace164","dimension":2,"metricType":"COSINE","idType":"Int64","autoID":false,"params":{"consistencyLevel":"Strong"}}`)},
	} {
		if _, e = admin.Do(ctx, r); e != nil {
			t.Fatal(e)
		}
	}
	open := func(id int64, target connections.MilvusConfig) *milvus.Session {
		t.Helper()
		s, e := milvus.OpenScopedSession(ctx, id, target, secret)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	current := open(164, cfg)
	var replacement contract.Session
	runtime := EngineRuntime(func(id int64) (contract.Session, error) {
		if current == nil || id != current.ProfileID() || !current.Alive() {
			return nil, contract.ErrRevoked
		}
		if replacement != nil {
			return replacement, nil
		}
		return current, nil
	})
	active := true
	s := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, QueryDialect: func(int64) string { return "milvus" }, Active: func(*Document) bool { return active }, Namespace: func(int64, string) contract.NamespaceRef { return current.Namespace("default") }})
	defer s.CloseAll()
	source := "POST /v2/vectordb/entities/upsert\n" + `{"dbName":"workspace164","collectionName":"workspace164","data":[{"id":9007199254740993,"title":"fault164; text\nnext","vector":[1,0]}]}`
	d := s.Open(16401, source, 164, "default", false)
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
		t.Fatal("native Milvus request editor not prepared", d.Error())
	}
	s.Run(nil, d)
	until := time.Now().Add(30 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(directory, "fault-started-workspace164.json")); e == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("native server did not acknowledge original write")
		}
		time.Sleep(time.Millisecond)
	}
	unsent := "POST /v2/vectordb/entities/upsert\n" + `{"dbName":"workspace164","collectionName":"workspace164","data":[{"id":502,"title":"must-not-replay164","vector":[0,1]}]}`
	d.Editor.Buffer.Set(unsent)
	active = false
	s.DisconnectProfile(164)
	if !d.Loading() || !d.NeedsRecovery() || !d.CancelRequested() {
		t.Fatal("disconnect settled before original executor")
	}
	if e = current.Close(); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(directory, "fault-release-workspace164"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	current = open(164, cfg)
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
	if d.Result() == nil || d.Result().Recovery == nil || d.queryRecovery == nil || d.ProfileID() != 0 || d.RecoveryProfile() != 164 || d.Editor.Buffer.String() != unsent || len(d.Result().Steps) != 1 || d.Result().Steps[0].State != "uncertain" {
		t.Fatal("disconnect discarded original completion", d.Error())
	}
	originalReceipt := d.Result().NativeJSON
	evidence := d.queryRecovery
	if evidence.QueryRecoveryScope() != milvusOriginalNamespace(164) || evidence.QueryRecoveryDocument() != 16401 || !evidence.QueryRecoveryBlocksWrites() {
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
			if tt.HasText("EXPLAIN") || tt.HasText("格式化 SQL") || tt.HasText("Connection #164 · default") || tt.HasText("连接 #164 · default") {
				t.Fatal("SQL controls on native request")
			}
			if e := tt.Click(locales.Text("原始执行回执")); e != nil {
				t.Fatal(e)
			}
			if s.nativeReceipt == nil || s.nativeReceipt.json != d.Result().NativeJSON {
				t.Fatal("receipt viewer substituted evidence")
			}
			expectedReceipt := d.Result().NativeJSON
			if e := tt.Click(locales.Text("复制完整回执")); e != nil || tt.Clipboard() != expectedReceipt {
				t.Fatal("clipboard replaced original receipt", e)
			}
			exportedPath := filepath.Join(directory, language+"-milvus-recovery164-"+stage+"-receipt.json")
			s.SetPersistence(nil, Files{SavePath: func(string) (string, error) { return exportedPath, nil }, WriteStream: queries.WriteStream}, nil)
			if e := tt.Click(locales.Text("导出完整回执")); e != nil {
				t.Fatal(e)
			}
			waitDocumentIO(t, s)
			exported, e := os.ReadFile(exportedPath)
			if e != nil || string(exported) != expectedReceipt {
				t.Fatal("export replaced original receipt", e)
			}

			if e := tt.Click(locales.Text("关闭")); e != nil {
				t.Fatal(e)
			}
			tt.Frame()
			file, e := os.Create(filepath.Join(directory, language+"-milvus-recovery164-"+stage+".png"))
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
		config connections.MilvusConfig
	}{{164, 16402, cfg}, {133, 16401, cfg}, {164, 16401, direct}} {
		session := open(target.id, target.config)
		lease, e := session.ReserveQuery(target.doc)
		if e != nil {
			t.Fatal(e)
		}
		if e = lease.(contract.QueryRecoveryLease).RestoreQueryRecovery(evidence); !errors.Is(e, milvus.ErrInvalid) {
			t.Fatal("foreign evidence accepted", e)
		}
		lease.Release()
		session.Close()
	}
	replacement, e = engines.OpenSession(ctx, connections.Profile{ID: 164, Kind: connections.SQLite, Database: filepath.Join(t.TempDir(), "replacement.sqlite")}, "")
	if e != nil {
		t.Fatal(e)
	}
	s.Recover(d)
	if !d.NeedsRecovery() || d.lease != nil || d.Error() != queryLanguageMismatch().Error() || d.queryRecovery != evidence || d.Result().NativeJSON != originalReceipt || d.Editor.Buffer.String() != unsent {
		replacement.Close()
		t.Fatal("actual SQLite replacement changed original uncertainty", d.Error())
	}
	replacement.Close()
	replacement = nil
	// Explicit reconnection to a changed endpoint must remain a recovery error.
	current.Close()
	current = open(164, direct)
	s.Recover(d)
	if !d.NeedsRecovery() || d.lease != nil || d.Editor.Buffer.String() != unsent || d.Result().NativeJSON != originalReceipt {
		t.Fatal("changed endpoint accepted recovery", d.Error())
	}
	current.Close()
	current = open(164, cfg)
	s.Recover(d)
	wait(func() bool { return !d.Preparing() })
	if d.NeedsRecovery() || d.Error() != "" || d.Result().NativeJSON != originalReceipt || d.Editor.Buffer.String() != unsent {
		t.Fatal("explicit original recovery replayed or lost evidence", d.Error())
	}
	capture("recovered")
	read := "POST /v2/vectordb/entities/query\n" + `{"dbName":"workspace164","collectionName":"workspace164","filter":"","limit":10,"outputFields":["*"],"consistencyLevel":"Strong"}`
	d.Editor.Buffer.Set(read)
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if d.Error() != "" || d.Result() == nil || len(d.Result().Sets) != 2 || len(d.Result().Sets[0].Rows) != 1 || !strings.Contains(d.Result().NativeJSON, "Unknown") || d.queryRecovery != evidence || sqlOutcomeNotice(*d.Result()) == "" {
		t.Fatal("new read replaced original uncertainty", d.Error())
	}
	afterRead := d.Result().NativeJSON
	capture("read")
	if !strings.Contains(sqlResultSummary(d), sqlOutcomeNotice(*d.Result())) {
		t.Fatal("later read hid original write uncertainty")
	}
	d.Editor.Buffer.Set("POST /v2/vectordb/entities/upsert\n{broken")
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if d.Error() == "" || d.Result() == nil || d.Result().NativeJSON != afterRead || d.queryRecovery != evidence {
		t.Fatal("invalid later request discarded original receipt")
	}
	d.Editor.Buffer.Set(unsent)
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if !errors.Is(d.queryError, contract.ErrQueryWriteUnknown) || d.Result() == nil || d.Result().NativeJSON == "" || d.Result().Steps[0].State != "not_started" || d.queryRecovery != evidence {
		t.Fatal("unknown document accepted subsequent write or lost receipt", d.Error())
	}
	capture("blocked")
	rows, e := admin.Do(ctx, milvus.Request{Method: "POST", Path: "/v2/vectordb/entities/query", Body: []byte(`{"dbName":"workspace164","collectionName":"workspace164","filter":"","limit":10,"outputFields":["*"],"consistencyLevel":"Strong"}`)})
	if e != nil {
		t.Fatal(e)
	}
	var records struct {
		Code int
		Data []struct {
			ID json.Number `json:"id"`
		}
	}
	if json.Unmarshal(rows.Body, &records) != nil || records.Code != 0 || len(records.Data) != 1 || records.Data[0].ID.String() != "9007199254740993" {
		t.Fatal("recovery or blocked write reached server")
	}
	final := d.Result().NativeJSON
	s.Close(d)
	if d.queryRecovery != nil || d.Editor != nil || d.result != nil {
		t.Fatal("close retained private document caches")
	}
	report := map[string]any{"native_desktop": false, "original_database": "workspace164", "original_collection": "workspace164", "original_receipt": json.RawMessage(originalReceipt), "after_read": json.RawMessage(afterRead), "blocked_receipt": json.RawMessage(final), "parked_completion_preserved": true, "new_session_restores_original_unknown": true, "foreign_profile_document_endpoint_rejected": true, "explicit_recovery_no_replay": true, "later_read_keeps_unknown": true, "further_write_not_submitted": true, "close_releases_private_caches": true, "clipboard_export_original_receipts": true, "connection_scope_header": true, "actual_sqlite_replacement_rejects_unknown": true}
	raw, e := json.MarshalIndent(report, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(directory, "native164-workspace.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func milvusOriginalNamespace(profile int64) contract.NamespaceRef {
	return contract.NamespaceRef{ProfileID: profile, Catalog: "workspace164"}
}
