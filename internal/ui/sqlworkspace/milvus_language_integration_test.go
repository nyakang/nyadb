package sqlworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/engines"
	"github.com/nyakang/nyadb/internal/services/milvus"
	"github.com/nyakang/nyadb/internal/services/queries"
	"github.com/nyakang/nyadb/internal/storage/localdb"
)

func TestMilvusWorkspaceLanguagePersistenceSelectionAndFiles(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_IT") != "1" {
		t.Skip("owned real Milvus fixture required")
	}
	raw, e := os.ReadFile(os.Getenv("NYADB_MILVUS_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	var f struct{ Gateway, Password, Evidence string }
	if json.Unmarshal(raw, &f) != nil || f.Gateway == "" {
		t.Fatal("invalid fixture")
	}
	ctx := context.Background()
	cfg := connections.MilvusConfig{Endpoint: f.Gateway + "/prefix", Username: "root", Database: "default"}
	open := func() contract.Session {
		t.Helper()
		v, e := milvus.OpenScopedSession(ctx, 168, cfg, f.Password)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { v.Close() })
		return v
	}
	current := open()
	dialect := "milvus"
	runtime := EngineRuntime(func(id int64) (contract.Session, error) {
		if current == nil || id != 168 {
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
	request := func(op, body string) string { return "POST /v2/vectordb/" + op + "\n" + body }
	d := s.Open(16801, "", 168, "default", false)
	s.Prepare(d)
	wait(d)
	run(d, request("collections/create", `{"dbName":"default","collectionName":"language164","dimension":2,"idType":"Int64","autoID":false,"metricType":"COSINE","params":{"consistencyLevel":"Strong"}}`))
	caret := request("entities/upsert", `{"dbName":"default","collectionName":"language164","data":[{"id":1,"vector":[1,0],"title":"caret; 猫😀\nnext"}]}`)
	d.Editor.Buffer.Set(caret)
	offset := strings.Index(caret, "; ") + 1
	d.Editor.Select(offset, offset)
	s.RunCurrent(nil, d)
	wait(d)
	if d.Error() != "" || d.Result().Steps[0].SQL != caret {
		t.Fatal("caret split native JSON", d.Error())
	}
	caretResult := *d.Result()
	selected := request("entities/upsert", `{"dbName":"default","collectionName":"language164","data":[{"id":2,"vector":[0,1],"title":"selected; 猫\nnext"}]}`)
	prefix := "unselected invalid prefix;\n"
	d.Editor.Buffer.Set(prefix + selected + "\ninvalid unselected tail;")
	d.Editor.Select(len(prefix), len(prefix+selected))
	s.RunSelection(nil, d)
	wait(d)
	if d.Error() != "" || d.Result().Steps[0].SQL != selected {
		t.Fatal("native selection changed", d.Error())
	}
	selectionResult := *d.Result()
	read := request("entities/query", `{"dbName":"default","collectionName":"language164","filter":"","limit":10,"outputFields":["*"],"consistencyLevel":"Strong"}`)
	run(d, read)
	if len(d.Result().Sets[0].Rows) != 2 {
		t.Fatal("native selected writes")
	}
	readResult := *d.Result()
	never := s.Open(16802, read, 168, "default", false)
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
	if e != nil || string(file) != read || !strings.HasSuffix(savedName, ".milvus") {
		t.Fatal("native text save", e)
	}
	loaded := s.Open(16803, "", 168, "default", false)
	s.Prepare(loaded)
	wait(loaded)
	s.SetPersistence(nil, Files{OpenPath: func() (string, error) { return filePath, nil }, Read: func(p string) (string, error) { v, e := os.ReadFile(p); return string(v), e }}, nil)
	s.OpenFile(loaded)
	waitDocumentIO(t, s)
	if loaded.Editor.Buffer.String() != read || loaded.Result() != nil || loaded.queryLanguage != "milvus" {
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
	namedRecord := queries.Named{ID: "milvus-original", Name: "Milvus original", Text: read, ProfileID: 168, Database: "default", QueryLanguage: "milvus", Revision: 1}
	if e = store.SaveNamed(ctx, namedRecord); e != nil {
		t.Fatal(e)
	}
	rows, e := repo.List(ctx, "query", 168)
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
	named, e := store.ListNamed(ctx, 168)
	if e != nil || len(named) != 1 || named[0].QueryLanguage != "milvus" {
		t.Fatal("named native parser restart", e)
	}
	for _, doc := range saved.Documents {
		if doc.QueryLanguage != "milvus" || doc.Text != read {
			t.Fatal("native parser snapshot lost")
		}
	}
	s.DisconnectProfile(168)
	current.Close()
	sqliteProfile := connections.Profile{ID: 168, Name: "Actual SQLite replacement", Kind: connections.SQLite, Database: filepath.Join(root, "replacement.sqlite")}
	current, e = engines.OpenSession(ctx, sqliteProfile, "")
	if e != nil {
		t.Fatal(e)
	}
	sqlite := current
	defer sqlite.Close()
	dialect = "sqlite"
	snapshot := saved.Documents[0]
	snapshot.ID = 16804
	restored := s.RestoreDocument(snapshot)
	namedDoc := s.Open(16805, "", 0, "", false)
	s.OpenNamed(namedDoc, named[0])
	for _, old := range []*Document{d, never, loaded, restored, namedDoc} {
		s.Recover(old)
		if !old.NeedsRecovery() || old.Preparing() || old.Error() != queryLanguageMismatch().Error() || old.Editor.Buffer.String() != read || old.queryLanguage != "milvus" {
			t.Fatal("actual SQLite replacement changed native parser", old.Error())
		}
	}
	if d.Result().NativeJSON != before {
		t.Fatal("language rejection replaced native receipt")
	}
	s.Rebind(namedDoc, 168)
	if namedDoc.queryLanguage != "milvus" || namedDoc.Error() != queryLanguageMismatch().Error() {
		t.Fatal("rebind changed original parser")
	}
	fresh := s.Open(16806, "SELECT 164", 168, "main", false)
	s.Prepare(fresh)
	wait(fresh)
	run(fresh, "SELECT 164")
	if len(fresh.Result().Rows) != 1 || fresh.Result().Rows[0][0] != "164" {
		t.Fatal("replacement was not a real SQLite executor")
	}
	sqliteResult := *fresh.Result()
	s.Close(fresh)
	current.Close()
	current = open()
	dialect = "milvus"
	for _, old := range []*Document{d, never, loaded, restored, namedDoc} {
		result := old.Result()
		s.Recover(old)
		wait(old)
		if old.NeedsRecovery() || old.Error() != "" || old.Editor.Buffer.String() != read || old.Result() != result {
			t.Fatal("original recovery replayed or changed text", old.Error())
		}
		run(old, read)
	}
	report := map[string]any{"caret": caretResult, "selection": selectionResult, "read": readResult, "sqlite_replacement": sqliteResult, "workspace": saved, "named": named, "file_text": string(file), "saved_name": savedName, "real_sqlite_encrypted_restart": true, "original_parser_restored": true, "actual_sqlite_replacement_rejected": true, "unsupported_file_picker_not_opened": !picked, "text_import_did_not_execute": true, "explicit_recovery_did_not_replay": true}
	raw, e = json.MarshalIndent(report, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, "native164-language.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
