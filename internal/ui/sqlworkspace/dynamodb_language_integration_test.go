package sqlworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dynamodb"
	"github.com/nyakang/nyadb/internal/services/engines"
	"github.com/nyakang/nyadb/internal/services/queries"
	"github.com/nyakang/nyadb/internal/storage/localdb"
)

func TestDynamoDBWorkspaceLanguagePersistenceSelectionAndFiles(t *testing.T) {
	f := dynamo180FixtureFor(t)
	ctx := context.Background()
	cfg := f.config()
	var mu sync.Mutex
	var observed []dynamodb.Request
	proxy := proxyDynamo180(t, f, func(_ http.ResponseWriter, r *http.Request, body []byte, _ int, _ []byte) bool {
		mu.Lock()
		observed = append(observed, dynamodb.Request{Operation: strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "DynamoDB_20120810."), Body: bytes.Clone(body)})
		mu.Unlock()
		return false
	})
	defer proxy.Close()
	cfg.Endpoint = proxy.URL
	open := func() contract.Session {
		t.Helper()
		v, e := dynamodb.OpenScopedSession(ctx, 180, cfg, f.Secret, f.Token)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { v.Close() })
		return v
	}
	current := open()
	dialect := "dynamodb"
	runtime := EngineRuntime(func(id int64) (contract.Session, error) {
		if current == nil || id != 180 {
			return nil, contract.ErrRevoked
		}
		return current, nil
	})
	s := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, QueryDialect: func(int64) string { return dialect }, Namespace: func(id int64, db string) contract.NamespaceRef {
		return contract.NamespaceRef{ProfileID: id, Catalog: db}
	}})
	defer s.CloseAll()
	wait := func(d *Document) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for (d.Loading() || d.Preparing()) && time.Now().Before(until) {
			s.Consume()
			time.Sleep(time.Millisecond)
		}
		s.Consume()
		if d.Loading() || d.Preparing() {
			t.Fatal("native workspace timeout", d.Error())
		}
	}
	run := func(d *Document, text string) {
		t.Helper()
		d.Editor.Buffer.Set(text)
		d.Editor.Select(0, 0)
		s.RunAll(nil, d)
		wait(d)
		if d.Error() != "" || d.Result() == nil {
			t.Fatal("native execution", d.Error())
		}
	}
	d := s.Open(18001, "", 180, "us-east-1", false)
	s.Prepare(d)
	wait(d)
	caret := "  INSERT INTO \"" + f.Table + "\" VALUE {'pk':'workspace180','sk':1,'_id':'real user id','amount':12345678901234567890.123456789012345678,'title':'caret; 猫😀'}  "
	d.Editor.Buffer.Set(caret)
	offset := strings.Index(caret, "; ") + 1
	d.Editor.Select(offset, offset)
	s.RunCurrent(nil, d)
	wait(d)
	if d.Error() != "" || d.Result().Steps[0].SQL != caret {
		t.Fatal("caret split native source", d.Error())
	}
	caretResult := *d.Result()
	selected := "  DBX DYNAMODB INSERT ITEM\ntable: \"" + f.Table + "\"\nkey: {\"pk\":\"workspace180\",\"sk\":2}\nitem: {\"pk\":\"workspace180\",\"sk\":2,\"title\":\"selected; 猫\\nnext\",\"_id\":\"second user id\"}\n "
	prefix := "unselected invalid prefix;\n"
	d.Editor.Buffer.Set(prefix + selected + "\ninvalid unselected tail;")
	d.Editor.Select(len(prefix), len(prefix+selected))
	s.RunSelection(nil, d)
	wait(d)
	if d.Error() != "" || d.Result().Steps[0].SQL != selected {
		t.Fatal("native selection changed", d.Error())
	}
	selectionResult := *d.Result()
	read := "\n DBX DYNAMODB QUERY / SCAN\ntable: \"" + f.Table + "\"\nfilter: {\"pk\":\"workspace180\"}\n"
	run(d, read)
	if len(d.Result().Sets[0].Rows) != 2 {
		t.Fatal("native selected writes")
	}
	readResult := *d.Result()
	mu.Lock()
	callsBeforeUnsupported := len(observed)
	mu.Unlock()
	s.Format(d)
	if d.Error() == "" || d.Editor.Buffer.String() != read {
		t.Fatal("format rewrote native source")
	}
	s.Explain(d)
	if d.Error() == "" || d.Editor.Buffer.String() != read || d.Loading() {
		t.Fatal("EXPLAIN executed")
	}
	mu.Lock()
	unchangedCalls := len(observed) == callsBeforeUnsupported
	mu.Unlock()
	if !unchangedCalls {
		t.Fatal("unsupported action performed native IO")
	}
	d.err = ""
	never := s.Open(18002, read, 180, "us-east-1", false)
	// Preserve native text through real files; file text import does not execute.
	filePath := ""
	savedName := ""
	root := t.TempDir()
	s.SetPersistence(nil, Files{SavePath: func(name string) (string, error) {
		savedName = name
		filePath = filepath.Join(root, name)
		return filePath, nil
	}, Write: func(p, v string) error { return os.WriteFile(p, []byte(v), 0600) }}, nil)
	s.Save(d, true, nil)
	waitDocumentIO(t, s)
	file, e := os.ReadFile(filePath)
	if e != nil || string(file) != read || !strings.HasSuffix(savedName, ".dynamodb") {
		t.Fatal("native text save", e)
	}
	loaded := s.Open(18003, "", 180, "us-east-1", false)
	s.Prepare(loaded)
	wait(loaded)
	s.SetPersistence(nil, Files{OpenPath: func() (string, error) { return filePath, nil }, Read: func(p string) (string, error) { v, e := os.ReadFile(p); return string(v), e }}, nil)
	s.OpenFile(loaded)
	waitDocumentIO(t, s)
	if loaded.Editor.Buffer.String() != read || loaded.Result() != nil || loaded.queryLanguage != "dynamodb" {
		t.Fatal("text import changed parser or executed")
	}
	picked := false
	s.SetPersistence(nil, Files{OpenPath: func() (string, error) { picked = true; return filePath, nil }, OpenReader: func(p string) (io.ReadCloser, error) { return os.Open(p) }}, nil)
	before := d.Result().NativeJSON
	s.RunFile(d)
	if picked || d.Loading() || d.Error() == "" || d.Result().NativeJSON != before || d.Editor.Buffer.String() != read {
		t.Fatal("unsupported file execution opened picker or replaced original")
	}
	run(loaded, read)
	// Persist actual encrypted records and reopen the local SQLite store.
	storePath := filepath.Join(root, "documents.sqlite")
	db, e := localdb.Open(storePath)
	if e != nil {
		t.Fatal(e)
	}
	key := &memoryWorkspaceKey{}
	repo := localdb.NewSQLRepository(db)
	store := queries.NewStore(repo, key)
	saved := s.Snapshot(d.id, []uint64{d.id, never.id})
	saved.Revision = 1
	if e = store.SaveWorkspace(ctx, saved); e != nil {
		t.Fatal(e)
	}
	namedRecord := queries.Named{ID: "dynamodb-original", Name: "DynamoDB original", Text: read, ProfileID: 180, Database: "us-east-1", QueryLanguage: "dynamodb", Revision: 1}
	if e = store.SaveNamed(ctx, namedRecord); e != nil {
		t.Fatal(e)
	}
	rows, e := repo.List(ctx, "query", 180)
	if e != nil || len(rows) != 1 || bytes.Contains(rows[0].Payload, []byte(read)) {
		t.Fatal("named text not encrypted", e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	db, e = localdb.Open(storePath)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	store = queries.NewStore(localdb.NewSQLRepository(db), key)
	saved, e = store.LoadWorkspace(ctx)
	if e != nil || len(saved.Documents) != 2 {
		t.Fatal("workspace restart", e)
	}
	named, e := store.ListNamed(ctx, 180)
	if e != nil || len(named) != 1 || named[0].QueryLanguage != "dynamodb" {
		t.Fatal("named native parser restart", e)
	}
	for _, doc := range saved.Documents {
		if doc.QueryLanguage != "dynamodb" || doc.Text != read {
			t.Fatal("native parser snapshot lost")
		}
	}
	s.DisconnectProfile(180)
	current.Close()
	sqliteProfile := connections.Profile{ID: 180, Name: "Actual SQLite replacement", Kind: connections.SQLite, Database: filepath.Join(root, "replacement.sqlite")}
	current, e = engines.OpenSession(ctx, sqliteProfile, "")
	if e != nil {
		t.Fatal(e)
	}
	sqlite := current
	defer sqlite.Close()
	dialect = "sqlite"
	snapshot := saved.Documents[0]
	snapshot.ID = 18004
	restored := s.RestoreDocument(snapshot)
	namedDoc := s.Open(18005, "", 0, "", false)
	s.OpenNamed(namedDoc, named[0])
	for _, old := range []*Document{d, never, loaded, restored, namedDoc} {
		s.Recover(old)
		if !old.NeedsRecovery() || old.Preparing() || old.Error() != queryLanguageMismatch().Error() || old.Editor.Buffer.String() != read || old.queryLanguage != "dynamodb" {
			t.Fatal("actual SQLite replacement changed native parser", old.Error())
		}
	}
	if d.Result().NativeJSON != before {
		t.Fatal("language rejection replaced native receipt")
	}
	s.Rebind(namedDoc, 180)
	if namedDoc.queryLanguage != "dynamodb" || namedDoc.Error() != queryLanguageMismatch().Error() {
		t.Fatal("rebind changed original parser")
	}
	fresh := s.Open(18006, "SELECT 180", 180, "main", false)
	s.Prepare(fresh)
	wait(fresh)
	run(fresh, "SELECT 180")
	if len(fresh.Result().Rows) != 1 || fresh.Result().Rows[0][0] != "180" {
		t.Fatal("replacement was not a real SQLite executor")
	}
	sqliteResult := *fresh.Result()
	s.Close(fresh)
	current.Close()
	current = open()
	dialect = "dynamodb"
	for _, old := range []*Document{d, never, loaded, restored, namedDoc} {
		result := old.Result()
		s.Recover(old)
		wait(old)
		if old.NeedsRecovery() || old.Error() != "" || old.Editor.Buffer.String() != read || old.Result() != result {
			t.Fatal("original recovery replayed or changed text", old.Error())
		}
		run(old, read)
	}
	mu.Lock()
	requests := append([]dynamodb.Request(nil), observed...)
	mu.Unlock()
	partiqlExact, dbxPut := false, false
	for _, r := range requests {
		var body map[string]json.RawMessage
		_ = json.Unmarshal(r.Body, &body)
		if r.Operation == "ExecuteStatement" {
			var source string
			_ = json.Unmarshal(body["Statement"], &source)
			partiqlExact = partiqlExact || source == caret
		}
		if r.Operation == "PutItem" && bytes.Contains(body["Item"], []byte("second user id")) {
			dbxPut = true
		}
	}
	if !partiqlExact || !dbxPut {
		t.Fatal("original request did not reach native service")
	}
	independent := []dynamodb.Receipt{readDynamo180(t, f, "workspace180", "1"), readDynamo180(t, f, "workspace180", "2")}
	report := map[string]any{"unsupported_format_explain_no_io": unchangedCalls, "native_desktop": false, "partiql_original_bytes": partiqlExact, "dbx_native_put": dbxPut, "observed_requests": requests, "independent": independent, "caret": caretResult, "selection": selectionResult, "read": readResult, "sqlite_replacement": sqliteResult, "workspace": saved, "named": named, "file_text": string(file), "saved_name": savedName, "real_sqlite_encrypted_restart": true, "original_parser_restored": true, "actual_sqlite_replacement_rejected": true, "unsupported_file_picker_not_opened": !picked, "text_import_did_not_execute": true, "explicit_recovery_did_not_replay": true}
	raw, e := json.MarshalIndent(report, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, "native180-language.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
