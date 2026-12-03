package sqlworkspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dynamodb"
	"github.com/nyakang/nyadb/internal/services/engines"
	"github.com/nyakang/nyadb/internal/services/queries"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestDynamoDBWorkspaceParkedDisconnectOriginalEvidenceAndRecovery(t *testing.T) {
	f := dynamo180FixtureFor(t)
	ctx := t.Context()
	cfg := f.config()
	arrived, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var writes atomic.Int32
	var nativeReply []byte
	var mu sync.Mutex
	proxy := proxyDynamo180(t, f, func(w http.ResponseWriter, r *http.Request, _ []byte, status int, body []byte) bool {
		if r.Header.Get("X-Amz-Target") == "DynamoDB_20120810.PutItem" {
			if writes.Add(1) == 1 {
				if status != 200 {
					t.Error("native write rejected before response loss")
				}
				mu.Lock()
				nativeReply = bytes.Clone(body)
				mu.Unlock()
				close(arrived)
				<-release
				conn, _, e := w.(http.Hijacker).Hijack()
				if e == nil {
					conn.Close()
				}
				return true
			}
		}
		return false
	})
	defer proxy.Close()
	defer unblock()
	cfg.Endpoint = proxy.URL
	open := func(id int64, target connections.DynamoDBConfig) *dynamodb.Session {
		t.Helper()
		s, e := dynamodb.OpenScopedSession(ctx, id, target, f.Secret, f.Token)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	current := open(181, cfg)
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
	s := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, QueryDialect: func(int64) string { return "dynamodb" }, Active: func(*Document) bool { return active }, Namespace: func(int64, string) contract.NamespaceRef { return current.Namespace("") }, ProfileName: func(int64) string { return "Original DynamoDB" }})
	defer s.CloseAll()
	source := "DBX DYNAMODB INSERT ITEM\ntable: \"" + f.Table + "\"\nkey: {\"pk\":\"recovery180\",\"sk\":9007199254740993}\nitem: {\"pk\":\"recovery180\",\"sk\":9007199254740993,\"_id\":\"real user id\",\"title\":\"original; 猫\\nnext\"}\n"
	d := s.Open(18101, source, 181, "us-east-1", false)
	s.Prepare(d)
	waitDynamo180(t, s, func() bool { return !d.Preparing() })
	if d.Error() != "" || d.restRequests() || !d.nativeCommands || d.queryLanguage != "dynamodb" {
		t.Fatal("wrong request editor", d.Error())
	}
	s.Run(nil, d)
	select {
	case <-arrived:
	case <-time.After(20 * time.Second):
		t.Fatal("native original write did not arrive")
	}
	unsent := strings.ReplaceAll(source, "recovery180", "recovery180_replay")
	d.Editor.Buffer.Set(unsent)
	active = false
	s.DisconnectProfile(181)
	if !d.Loading() || !d.NeedsRecovery() || !d.CancelRequested() {
		t.Fatal("disconnect settled before original executor")
	}
	current.Close()
	unblock()
	current = open(181, cfg)
	until := time.Now().Add(15 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if len(d.results) != 1 {
		t.Fatal("completion not buffered")
	}
	s.Consume()
	s.Recover(d)
	if !d.Loading() || !d.NeedsRecovery() || d.Result() != nil {
		t.Fatal("parked completion consumed")
	}
	active = true
	waitDynamo180(t, s, func() bool { return !d.Loading() })
	if d.Result() == nil || d.queryRecovery == nil || d.ProfileID() != 0 || d.RecoveryProfile() != 181 || d.Editor.Buffer.String() != unsent || d.Result().Steps[0].State != "uncertain" {
		t.Fatal("original completion lost", d.Error())
	}
	originalReceipt := d.Result().NativeJSON
	evidence := d.queryRecovery
	if evidence.QueryRecoveryScope() != (contract.NamespaceRef{ProfileID: 181, Catalog: "us-east-1"}) || evidence.QueryRecoveryDocument() != 18101 || !evidence.QueryRecoveryBlocksWrites() {
		t.Fatal("original identity changed")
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
			for _, bad := range []string{"EXPLAIN", "格式化 SQL", "格式化 JSON", "Format SQL", "Format JSON", "MongoDB", "Qdrant", "REST"} {
				if tt.HasText(bad) {
					t.Fatal("foreign or unsupported controls", bad)
				}
			}
			if d.Editor.Label != locales.Text("DynamoDB 请求编辑器") {
				t.Fatal("native editor label")
			}
			if e := tt.Click(locales.Text("原始执行回执")); e != nil {
				t.Fatal(e)
			}
			if s.nativeReceipt == nil || s.nativeReceipt.json != d.Result().NativeJSON {
				t.Fatal("receipt viewer replaced evidence")
			}
			expected := d.Result().NativeJSON
			if e := tt.Click(locales.Text("复制完整回执")); e != nil || tt.Clipboard() != expected {
				t.Fatal("complete clipboard", e)
			}
			path := filepath.Join(f.Evidence, language+"-dynamodb180-"+stage+"-receipt.json")
			s.SetPersistence(nil, Files{SavePath: func(string) (string, error) { return path, nil }, WriteStream: queries.WriteStream}, nil)
			if e := tt.Click(locales.Text("导出完整回执")); e != nil {
				t.Fatal(e)
			}
			waitDocumentIO(t, s)
			raw, e := os.ReadFile(path)
			if e != nil || string(raw) != expected {
				t.Fatal("complete receipt export", e)
			}
			if e = tt.Click(locales.Text("关闭")); e != nil {
				t.Fatal(e)
			}
			tt.Frame()
			file, e := os.Create(filepath.Join(f.Evidence, language+"-dynamodb180-"+stage+".png"))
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
	for _, target := range []struct {
		id     int64
		doc    uint64
		config connections.DynamoDBConfig
	}{{181, 18102, cfg}, {182, 18101, cfg}, {181, 18101, f.config()}} {
		other := open(target.id, target.config)
		l, e := other.ReserveQuery(target.doc)
		if e != nil {
			t.Fatal(e)
		}
		if e = l.(contract.QueryRecoveryLease).RestoreQueryRecovery(evidence); !errors.Is(e, dynamodb.ErrInvalid) {
			t.Fatal("foreign evidence accepted", e)
		}
		l.Release()
		other.Close()
	}
	var e error
	replacement, e = engines.OpenSession(ctx, connections.Profile{ID: 181, Kind: connections.SQLite, Database: filepath.Join(t.TempDir(), "actual-replacement.sqlite")}, "")
	if e != nil {
		t.Fatal(e)
	}
	s.Recover(d)
	if !d.NeedsRecovery() || d.lease != nil || d.Error() != queryLanguageMismatch().Error() || d.queryRecovery != evidence || d.Result().NativeJSON != originalReceipt || d.Editor.Buffer.String() != unsent {
		t.Fatal("actual SQLite replacement redirected document", d.Error())
	}
	replacement.Close()
	replacement = nil
	current.Close()
	current = open(181, f.config())
	s.Recover(d)
	if !d.NeedsRecovery() || d.lease != nil || d.Result().NativeJSON != originalReceipt {
		t.Fatal("foreign endpoint admitted recovery")
	}
	current.Close()
	current = open(181, cfg)
	s.Recover(d)
	waitDynamo180(t, s, func() bool { return !d.Preparing() })
	if d.NeedsRecovery() || d.Error() != "" || d.Result().NativeJSON != originalReceipt || d.Editor.Buffer.String() != unsent || writes.Load() != 1 {
		t.Fatal("explicit recovery changed/replayed original", d.Error())
	}
	capture("recovered")
	read := "SELECT * FROM \"" + f.Table + "\" WHERE \"pk\"='recovery180' AND \"sk\"=9007199254740993"
	d.Editor.Buffer.Set(read)
	s.Run(nil, d)
	waitDynamo180(t, s, func() bool { return !d.Loading() })
	if d.Error() != "" || d.Result() == nil || len(d.Result().Sets) != 2 || len(d.Result().Sets[0].Rows) != 1 || d.queryRecovery != evidence || !reflect.DeepEqual(receiptDynamo180(t, d.Result()).Unknown, receiptDynamo180(t, &contract.SQLResult{NativeJSON: originalReceipt}).Unknown) {
		t.Fatal("later read overwrote original", d.Error())
	}
	afterRead := d.Result().NativeJSON
	capture("read")
	if !strings.Contains(sqlResultSummary(d), sqlOutcomeNotice(*d.Result())) {
		t.Fatal("read hid unknown write")
	}
	d.Editor.Buffer.Set("DBX DYNAMODB INSERT ITEM\n{broken")
	s.Run(nil, d)
	waitDynamo180(t, s, func() bool { return !d.Loading() })
	if d.Error() == "" || d.Result().NativeJSON != afterRead || d.queryRecovery != evidence {
		t.Fatal("invalid text discarded original evidence")
	}
	d.Editor.Buffer.Set(unsent)
	s.Run(nil, d)
	waitDynamo180(t, s, func() bool { return !d.Loading() })
	if !errors.Is(d.queryError, contract.ErrQueryWriteUnknown) || d.Result().Steps[0].State != "not_started" || writes.Load() != 1 {
		t.Fatal("blocked write submitted", d.Error())
	}
	capture("blocked")
	original := readDynamo180(t, f, "recovery180", "9007199254740993")
	absent := readDynamo180(t, f, "recovery180_replay", "9007199254740993")
	if !bytes.Contains(original.Body, []byte("real user id")) || bytes.Contains(absent.Body, []byte("Item")) {
		t.Fatal("independent effect disagrees")
	}
	final := d.Result().NativeJSON
	s.Close(d)
	if d.queryRecovery != nil || d.Editor != nil || d.result != nil {
		t.Fatal("close retained private caches")
	}
	mu.Lock()
	reply := bytes.Clone(nativeReply)
	mu.Unlock()
	saveDynamo180(t, f, "native180-workspace", map[string]any{"native_desktop": false, "original_receipt": json.RawMessage(originalReceipt), "after_read": json.RawMessage(afterRead), "blocked_receipt": json.RawMessage(final), "original_read": original, "absent_read": absent, "original_native_response": json.RawMessage(reply), "writes": writes.Load(), "parked_completion_preserved": true, "explicit_recovery_no_replay": true, "later_read_keeps_unknown": true, "foreign_profile_document_endpoint_rejected": true, "actual_sqlite_replacement_rejects_unknown": true, "complete_clipboard_and_export": true, "close_releases_private_caches": true, "original_region_preserved": true})
}
