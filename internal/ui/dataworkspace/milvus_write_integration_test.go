package dataworkspace

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/milvus"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestMilvusWriteSharedGridConfirmationUnknownAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_WRITE_IT") != "1" {
		t.Skip("owned native write fixture required")
	}
	milvusWriteSharedGridScenario(t, "writeui168", "write168-ui", "FloatVector", 2, "[1,0]", "[1,0]", "[0,1]")
}

func milvusWriteSharedGridScenario(t *testing.T, database, evidenceLabel, vectorType string, dimension int, initialVector, updatedVector, insertedVector string, options ...milvusGeneratedScenario) {
	var mode milvusGeneratedScenario
	if len(options) > 0 {
		mode = options[0]
	}
	t.Helper()
	raw, e := os.ReadFile(os.Getenv("NYADB_MILVUS_DEPLOYMENT_FIXTURE"))
	if e != nil {
		t.Fatal(e)
	}
	var f struct {
		Version, Password, CA, Evidence string
		Targets                         []struct{ Endpoint string }
	}
	if json.Unmarshal(raw, &f) != nil || len(f.Targets) == 0 {
		t.Fatal("fixture")
	}
	cfg := connections.MilvusConfig{Endpoint: f.Targets[0].Endpoint, Username: "root", Database: "default", TLSMode: "verify-full", CAFile: f.CA, ServerName: "milvus.fixture", RequestTimeoutSeconds: 10}
	ctx := context.Background()
	var admin *milvus.Client
	deadline := time.Now().Add(120 * time.Second)
	for {
		admin, e = milvus.Open(ctx, cfg, f.Password)
		if e == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(e)
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer admin.Close()
	run := func(op string, body any) milvus.Receipt {
		t.Helper()
		raw, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		receipt, e := admin.Do(ctx, milvus.Request{Method: "POST", Path: "/v2/vectordb/" + op, Body: raw})
		if e != nil {
			t.Fatal("native fixture", e)
		}
		return receipt
	}
	run("databases/create", map[string]any{"dbName": database})
	vectorField := map[string]any{"fieldName": "vector", "dataType": vectorType}
	if dimension > 0 {
		vectorField["elementTypeParams"] = map[string]any{"dim": strconv.Itoa(dimension)}
	}
	indexType, metric := "AUTOINDEX", "COSINE"
	if vectorType == "BinaryVector" {
		metric = "JACCARD"
	} else if vectorType == "SparseFloatVector" {
		indexType, metric = "SPARSE_INVERTED_INDEX", "IP"
	}
	primary := map[string]any{"fieldName": "id", "dataType": "Int64", "isPrimary": true}
	if mode.autoID == "VarChar" {
		primary["dataType"] = "VarChar"
		primary["elementTypeParams"] = map[string]any{"max_length": "128"}
	}
	fields := []any{primary, vectorField, map[string]any{"fieldName": "title", "dataType": "VarChar", "elementTypeParams": map[string]any{"max_length": "128"}}, map[string]any{"fieldName": "payload", "dataType": "JSON"}, map[string]any{"fieldName": "preserved", "dataType": "VarChar", "nullable": true, "elementTypeParams": map[string]any{"max_length": "128"}}}
	if mode.arrayType != "" {
		fields = append(fields, map[string]any{"fieldName": "items", "dataType": "Array", "elementDataType": mode.arrayType, "elementTypeParams": map[string]any{"max_capacity": "8", "max_length": "128"}})
	}
	if mode.geometry {
		fields = append(fields, map[string]any{"fieldName": "shape", "dataType": "Geometry", "nullable": true})
	}
	if mode.defaults {
		fields = append(fields, map[string]any{"fieldName": "status", "dataType": "VarChar", "defaultValue": "new", "elementTypeParams": map[string]any{"max_length": "128"}}, map[string]any{"fieldName": "counter", "dataType": "Int64", "defaultValue": json.Number("9007199254740993")}, map[string]any{"fieldName": "note", "dataType": "VarChar", "nullable": true, "elementTypeParams": map[string]any{"max_length": "128"}}, map[string]any{"fieldName": "items", "dataType": "Array", "elementDataType": "Int64", "nullable": true, "elementTypeParams": map[string]any{"max_capacity": "8"}})
	}
	schema := map[string]any{"autoId": mode.autoID != "", "enableDynamicField": false, "fields": fields}
	if mode.bm25 {
		fields[1] = map[string]any{"fieldName": "vector", "dataType": "SparseFloatVector"}
		fields[2].(map[string]any)["elementTypeParams"] = map[string]any{"max_length": "128", "enable_analyzer": true}
		schema["functions"] = []any{map[string]any{"name": "title_bm25", "type": "BM25", "inputFieldNames": []string{"title"}, "outputFieldNames": []string{"vector"}, "params": map[string]any{}}}
		indexType, metric = "SPARSE_INVERTED_INDEX", "BM25"
	}
	run("collections/create", map[string]any{"dbName": database, "collectionName": "entities", "schema": schema, "indexParams": []any{map[string]any{"fieldName": "vector", "indexName": "vector_idx", "metricType": metric, "indexType": indexType}}, "params": map[string]any{"consistencyLevel": "Strong"}})
	if mode.geometry && f.Version == "2.5.10" {
		milvusUnsupportedGeometryGrid(t, cfg, f.Password, f.Evidence, database)
		return
	}
	entity := map[string]any{"id": json.Number("9007199254740993"), "vector": json.RawMessage(initialVector), "title": "original", "preserved": "keep", "payload": map[string]any{"exact": json.Number("9007199254740993"), "kind": "object"}}
	if mode.autoID != "" {
		delete(entity, "id")
	}
	if mode.bm25 {
		delete(entity, "vector")
	}
	if mode.arrayType != "" {
		entity["items"] = json.RawMessage(mode.initialArray)
	}
	if mode.geometry {
		entity["shape"] = "POINT EMPTY"
	}
	if mode.defaults {
		entity["status"] = "custom"
		entity["counter"] = 7
		entity["note"] = "original"
		entity["items"] = nil
	}
	run("entities/insert", map[string]any{"dbName": database, "collectionName": "entities", "data": []any{entity}})

	ca, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("native CA")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "milvus.fixture", MinVersion: tls.VersionTLS12}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	var lose atomic.Bool
	var writes atomic.Int32
	observed := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		input, e := io.ReadAll(io.LimitReader(r.Body, milvus.RequestLimit))
		if e != nil {
			http.Error(w, "input", 502)
			return
		}
		req, e := http.NewRequestWithContext(r.Context(), r.Method, f.Targets[0].Endpoint+r.URL.RequestURI(), bytes.NewReader(input))
		if e != nil {
			http.Error(w, "request", 502)
			return
		}
		req.Header.Set("Authorization", r.Header.Get("Authorization"))
		req.Header.Set("Content-Type", "application/json")
		response, e := client.Do(req)
		if e != nil {
			http.Error(w, "native upstream", 502)
			return
		}
		defer response.Body.Close()
		body, e := io.ReadAll(io.LimitReader(response.Body, milvus.ResponseLimit))
		if e != nil {
			http.Error(w, "native response", 502)
			return
		}
		if strings.HasSuffix(r.URL.Path, "entities/upsert") || strings.HasSuffix(r.URL.Path, "entities/delete") || strings.HasSuffix(r.URL.Path, "entities/insert") {
			writes.Add(1)
			if lose.Load() {
				observed <- bytes.Clone(body)
				connection, _, e := w.(http.Hijacker).Hijack()
				if e == nil {
					connection.Close()
				}
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(response.StatusCode)
		w.Write(body)
	}))
	defer server.Close()
	config := cfg
	config.Endpoint = server.URL
	config.TLSMode = "disable"
	config.CAFile = ""
	config.ServerName = ""
	handle, e := milvus.OpenScopedSession(ctx, 168, config, f.Password)
	if e != nil {
		t.Fatal(e)
	}
	defer handle.Close()
	active := Session{ProfileID: 168, Generation: 1, Connected: true}
	runtime := contract.ComposeData(handle)
	s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(id int64) Session {
		return Session{ProfileID: id, Generation: active.Generation, Connected: handle.Alive()}
	}, RuntimeFor: func(int64) Runtime { return runtime }})
	defer s.CloseAll()
	object := handle.Namespace(database).Object("table", "entities")
	d := s.OpenObject(1, object, handle.Capabilities())
	d.edit.Batch = true
	wait := func(done func() bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(deadline) {
			s.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		s.Consume(ui.Services{})
		if !done() {
			t.Fatal("native write UI did not settle")
		}
	}
	s.Load(ui.Services{}, d, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || len(d.page.Rows) != 1 {
		t.Fatal(d.err)
	}
	key, title := slices.Index(d.page.Columns, "id"), slices.Index(d.page.Columns, "title")
	originalID := d.page.Rows[0][key].Text
	if mode.bm25 && slices.Contains(d.page.Columns, "vector") {
		t.Fatal("generated vector fabricated")
	}
	if mode.arrayType != "" {
		i := slices.Index(d.page.Columns, "items")
		if i < 0 || d.page.Rows[0][i].Value.Kind != contract.JSON || d.page.Rows[0][i].Text != mode.initialArray {
			t.Fatal("typed initial array")
		}
	}
	if mode.geometry {
		column := slices.Index(d.page.Columns, "shape")
		if column < 0 || d.page.Rows[0][column].Text != "POINT EMPTY" || d.page.ColumnMetadata[column].ValueKind != contract.Text {
			t.Fatal("native empty Geometry presentation")
		}
	}
	checkDefaults := func(initial bool) {
		t.Helper()
		if !mode.defaults {
			return
		}
		status, counter, note, items := slices.Index(d.page.Columns, "status"), slices.Index(d.page.Columns, "counter"), slices.Index(d.page.Columns, "note"), slices.Index(d.page.Columns, "items")
		if status < 0 || counter < 0 || note < 0 || items < 0 || d.page.ColumnMetadata[status].Default == nil || d.page.ColumnMetadata[counter].Default == nil {
			t.Fatal("native default metadata absent from grid")
		}
		row := d.page.Rows[0]
		if initial {
			if row[status].Text != "custom" || row[counter].Text != "7" || row[note].Text != "original" || !row[items].Null {
				t.Fatal("initial default/nullable grid")
			}
		} else {
			if row[status].Text != "new" || row[counter].Text != "9007199254740992" || !row[note].Null || row[items].Text != "[]" {
				t.Fatal("native default reset/null/empty grid")
			}
		}
	}
	checkDefaults(true)
	payloadColumn := slices.Index(d.page.Columns, "payload")
	if payloadColumn < 0 || d.page.Rows[0][payloadColumn].Value.Kind != contract.JSON || !strings.Contains(d.page.Rows[0][payloadColumn].Text, "9007199254740993") {
		t.Fatal("native declared JSON grid type/precision")
	}
	if mysqlDataCanEdit(d, 0, key) || !mysqlDataCanEdit(d, 0, title) {
		t.Fatal("original primary edit policy")
	}
	stage := func(text string) {
		t.Helper()
		title = slices.Index(d.page.Columns, "title")
		s.setMySQLDataCell(ui.Services{}, d, 0, title, contract.DataValue{Kind: contract.Text, Text: text})
		if text == "updated" && mode.defaults {
			for _, field := range []string{"status", "counter", "note"} {
				s.setMySQLDataCell(ui.Services{}, d, 0, slices.Index(d.page.Columns, field), contract.DataValue{Default: true})
			}
			s.setMySQLDataCell(ui.Services{}, d, 0, slices.Index(d.page.Columns, "items"), contract.DataValue{Kind: contract.JSON, Text: "[]"})
		}
		if text == "updated" && mode.geometry {
			column := slices.Index(d.page.Columns, "shape")
			s.beginMySQLCellEdit(ui.Services{}, d, 0, column, false)
			if d.edit.Editor == nil {
				t.Fatal("native WKT editor blocked", d.edit.Err)
			}
			d.edit.Editor.Text = "LINESTRING (0 0, 1 1, 2 2)"
			s.finishMySQLCellEdit(d, true)
		}
		if text == "updated" && mode.arrayType != "" {
			s.setMySQLDataCell(ui.Services{}, d, 0, slices.Index(d.page.Columns, "items"), contract.DataValue{Kind: contract.JSON, Text: mode.updatedArray})
		}
		if text == "updated" && !mode.bm25 {
			column := slices.Index(d.page.Columns, "vector")
			if column < 0 || d.page.Rows[0][column].Value.Kind != contract.JSON {
				t.Fatal("native vector grid JSON type")
			}
			s.setMySQLDataCell(ui.Services{}, d, 0, column, contract.DataValue{Kind: contract.JSON, Text: updatedVector})
		}
		if !d.HasDraft() {
			t.Fatal("native draft absent")
		}
	}
	preview := func() {
		t.Helper()
		s.Save(ui.Services{}, d)
		wait(func() bool { return d.mutation.results == nil })
		if !d.mutation.open || d.mutation.plan == nil || d.mutation.presentation == nil {
			t.Fatal("native immutable preview", d.edit.Err)
		}
	}
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	frame := func(width, height int) *ui.Tester {
		return ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d); s.Modals(c) }, width, height)
	}
	// Canceling the original preview releases it, while retaining the draft.
	stage("updated")
	preview()
	tt := frame(1280, 800)
	tt.SetLocale(locale)
	tt.Frame()
	if e = tt.Click(locales.Text("取消")); e != nil {
		t.Fatal(e)
	}
	tt.Frame()
	if d.mutation.plan != nil || !d.HasDraft() || writes.Load() != 0 {
		t.Fatal("cancel submitted or lost draft")
	}
	// Park a complete native preview on its original profile.
	s.Save(ui.Services{}, d)
	active.ProfileID = 999
	deadline = time.Now().Add(30 * time.Second)
	for len(d.mutation.results) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if !d.edit.Busy || d.mutation.open || len(d.mutation.results) != 1 {
		t.Fatal("parked preview consumed")
	}
	active.ProfileID = 168
	wait(func() bool { return d.mutation.results == nil })
	if !d.mutation.open {
		t.Fatal(d.edit.Err)
	}
	originalPreview := d.mutation.snapshot.NativeJSON
	if mode.autoID != "" && !strings.Contains(d.mutation.presentation.Hint, "新主键") {
		t.Fatal("missing generated key warning")
	}
	capture := func(stage, expected, copyLabel, copyValue string) {
		t.Helper()
		if mode.arrayType != "" {
			// Exercise the mature grid's user layout so the newly edited Array
			// and search score are visible in both accepted viewport sizes.
			d.grid.Columns.Order = []string{"id", "items", "distance", "title", "vector", "payload", "preserved"}
			d.grid.Columns.Widths = map[string]float32{"id": 150, "items": 300, "distance": 90, "title": 130, "vector": 100}
		}
		if mode.geometry {
			d.grid.Columns.Order = []string{"id", "shape", "distance", "title", "vector", "payload", "preserved"}
			d.grid.Columns.Widths = map[string]float32{"id": 150, "shape": 300, "distance": 90, "title": 130, "vector": 100}
		}
		if mode.defaults {
			d.grid.Columns.Order = []string{"id", "status", "counter", "note", "items", "title", "distance", "vector", "payload", "preserved"}
			d.grid.Columns.Widths = map[string]float32{"id": 150, "status": 90, "counter": 180, "note": 80, "items": 80, "title": 80, "distance": 90}
		}
		for _, language := range []string{"en", "zh-Hans"} {
			locale = language
			for _, size := range [][2]int{{1280, 800}, {720, 520}} {
				tt := frame(size[0], size[1])
				tt.SetLocale(locale)
				tt.Frame()
				if !tt.HasText(locales.Text(expected)) {
					t.Fatal("native write presentation missing", stage, tt.Texts())
				}
				if copyLabel != "" {
					if e := tt.Click(locales.Text(copyLabel)); e != nil || tt.Clipboard() != copyValue {
						t.Fatal("complete original copy", e)
					}
				}
				file, e := os.Create(filepath.Join(f.Evidence, evidenceLabel+"-"+language+"-"+strconv.Itoa(size[0])+"-"+stage+".png"))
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
	}
	capture("confirm", "确认 Milvus 实体写入", "复制完整预览", originalPreview)
	if !strings.Contains(originalPreview, `"title":"updated"`) || !strings.Contains(originalPreview, `"preserved":"keep"`) {
		t.Fatal("whole replacement not reviewable")
	}
	locale = "en"
	tt = frame(1280, 800)
	tt.SetLocale(locale)
	tt.Frame()
	if e = tt.Click(locales.Text("确认并提交更改")); e != nil {
		t.Fatal(e)
	}
	active.ProfileID = 999
	deadline = time.Now().Add(30 * time.Second)
	for len(d.edit.Results) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if !d.edit.Busy || !d.HasDraft() || len(d.edit.Results) != 1 {
		t.Fatal("parked write published")
	}
	active.ProfileID = 168
	wait(func() bool { return !d.edit.Busy && !d.loading })
	if d.HasDraft() || d.edit.Err != "" || d.page.Rows[0][slices.Index(d.page.Columns, "title")].Text != "updated" || writes.Load() != 1 {
		t.Fatal("native write grid acceptance", d.edit.Err)
	}
	if !mode.bm25 && d.page.Rows[0][slices.Index(d.page.Columns, "vector")].Text != updatedVector {
		t.Fatal("native vector edit did not reach shared grid")
	}
	if mode.arrayType != "" && d.page.Rows[0][slices.Index(d.page.Columns, "items")].Text != mode.updatedArray {
		t.Fatal("array edit not applied")
	}
	checkDefaults(false)
	updatedID := d.page.Rows[0][slices.Index(d.page.Columns, "id")].Text
	if mode.autoID != "" && updatedID == originalID {
		t.Fatal("AutoID did not replace original key")
	}
	success := d.nativeReceipt.JSON
	d.nativeReceipt.Open = true
	capture("receipt", "Milvus 原生写入回执", "复制完整回执", success)
	d.nativeReceipt.Open = false
	capture("grid", "Milvus 搜索", "", "")
	typedSearch := ""
	if strings.HasPrefix(evidenceLabel, "types169-") || mode.bm25 || mode.arrayType != "" || mode.geometry || mode.defaults {
		d.selectorDraft = `{"data":[` + updatedVector + `],"annsField":"vector","limit":1}`
		if mode.bm25 {
			d.selectorDraft = `{"data":["updated"],"annsField":"vector","limit":1}`
		}
		s.applyDataSelector(ui.Services{}, d)
		wait(func() bool { return !d.loading })
		if d.err != "" || len(d.page.Rows) != 1 || len(d.page.RowRefs) != 0 || len(d.page.RowSnapshots) != 0 || d.page.Editable == nil || *d.page.Editable {
			t.Fatal("typed native search became editable", d.err)
		}
		column := slices.Index(d.page.Columns, "vector")
		if !mode.bm25 && (column < 0 || d.page.Rows[0][column].Text != updatedVector || d.page.Rows[0][column].Value.Kind != contract.JSON) {
			t.Fatal("native search vector presentation")
		}
		if mode.bm25 && column >= 0 {
			t.Fatal("generated vector search fabricated")
		}
		if mode.arrayType != "" {
			column := slices.Index(d.page.Columns, "items")
			if column < 0 || d.page.Rows[0][column].Text != mode.updatedArray {
				t.Fatal("search array conversion")
			}
		}
		if mode.geometry && d.page.Rows[0][slices.Index(d.page.Columns, "shape")].Text != "LINESTRING (0 0, 1 1, 2 2)" {
			t.Fatal("native Geometry search text")
		}
		checkDefaults(false)
		typedSearch = d.page.NativeReadJSON
		capture("search", "Milvus 搜索", "", "")
		d.selectorDraft = `{}`
		s.applyDataSelector(ui.Services{}, d)
		wait(func() bool { return !d.loading })
		if d.err != "" || len(d.page.RowRefs) != 1 {
			t.Fatal("typed browse lost original entity", d.err)
		}
	}
	// Insert and delete use the same explicit preview and original qualified key.
	s.stageMySQLDataRecord(ui.Services{}, d, nil)
	d.edit.Editor = nil
	for _, draft := range d.edit.Drafts {
		if draft.Kind == "insert" {
			draft.Values = map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: "2"}, "vector": {Kind: contract.JSON, Text: insertedVector}, "title": {Kind: contract.Text, Text: "new"}, "payload": {Kind: contract.JSON, Text: `{"new":true}`}}
			if mode.autoID != "" {
				delete(draft.Values, "id")
			}
			if mode.bm25 {
				delete(draft.Values, "vector")
			}
			if mode.geometry {
				draft.Values["shape"] = contract.DataValue{Kind: contract.Text, Text: "POINT (1 2)"}
			}
			if mode.arrayType != "" {
				draft.Values["items"] = contract.DataValue{Kind: contract.JSON, Text: mode.initialArray}
			}
		}
	}
	preview()
	s.confirmDataMutation(ui.Services{}, d)
	wait(func() bool { return !d.edit.Busy && !d.loading })
	if d.HasDraft() || d.edit.Err != "" || len(d.page.Rows) != 2 {
		t.Fatal("native grid insert", d.edit.Err)
	}
	added := -1
	key = slices.Index(d.page.Columns, "id")
	for i, row := range d.page.Rows {
		if row[key].Text == "2" && mode.autoID == "" || mode.autoID != "" && row[slices.Index(d.page.Columns, "title")].Text == "new" {
			added = i
		}
	}
	if added < 0 {
		t.Fatal("native inserted key")
	}
	s.deleteMySQLDataRecords(ui.Services{}, d, added)
	preview()
	s.confirmDataMutation(ui.Services{}, d)
	wait(func() bool { return !d.edit.Busy && !d.loading })
	if d.HasDraft() || d.edit.Err != "" || len(d.page.Rows) != 1 || writes.Load() != 3 {
		t.Fatal("native grid delete", d.edit.Err)
	}
	// Native upsert succeeds, but this document never receives its acknowledgement.
	stage("unknown")
	preview()
	lose.Store(true)
	s.confirmDataMutation(ui.Services{}, d)
	var native []byte
	select {
	case native = <-observed:
	case <-time.After(20 * time.Second):
		t.Fatal("native unknown write not observed")
	}
	wait(func() bool { return !d.edit.Busy })
	if d.edit.Uncertain == nil || !d.edit.Uncertain.CommitUncertain || !d.HasDraft() || d.nativeReceipt.JSON == "" || writes.Load() != 4 {
		t.Fatal("unknown native receipt discarded", d.edit.Err)
	}
	unknown := d.nativeReceipt.JSON
	d.edit.SaveErrorOpen = false
	d.nativeReceipt.Open = true
	capture("unknown", "Milvus 原生写入回执", "复制完整回执", unknown)
	d.nativeReceipt.Open = false
	path := filepath.Join(f.Evidence, evidenceLabel+"-unknown-receipt.json")
	s.exportNativeWriteReceipt(ui.Services{}, d, func(mygo.SaveDialogOptions) (string, error) { return path, nil })
	wait(func() bool { return d.nativeReceipt.Results == nil })
	raw, e = os.ReadFile(path)
	if e != nil || string(raw) != unknown {
		t.Fatal("original complete receipt export", e)
	}
	s.Save(ui.Services{}, d)
	s.Load(ui.Services{}, d, true)
	if d.edit.Busy || d.loading || writes.Load() != 4 || d.nativeReceipt.JSON != unknown {
		t.Fatal("unknown write replayed")
	}
	read := run("entities/query", map[string]any{"dbName": database, "collectionName": "entities", "filter": "", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
	var result struct {
		Code int
		Data []map[string]any
	}
	decoder := json.NewDecoder(bytes.NewReader(read.Body))
	decoder.UseNumber()
	if decoder.Decode(&result) != nil || result.Code != 0 || len(result.Data) != 1 || result.Data[0]["title"] != "unknown" || result.Data[0]["preserved"] != "keep" {
		t.Fatal("native independent observation")
	}
	if mode.autoID != "" {
		id := result.Data[0]["id"]
		if mode.autoID == "Int64" {
			if _, ok := id.(json.Number); !ok {
				t.Fatal("generated key type")
			}
		} else {
			if _, ok := id.(string); !ok {
				t.Fatal("generated key type")
			}
		}
		if fmt.Sprint(id) == updatedID {
			t.Fatal("unknown write failed to replace key")
		}
	}
	wire, ok := result.Data[0]["payload"].(string)
	if !ok {
		t.Fatal("native declared JSON wire shape")
	}
	var payload map[string]any
	decoder = json.NewDecoder(strings.NewReader(wire))
	decoder.UseNumber()
	if decoder.Decode(&payload) != nil || payload["exact"] != json.Number("9007199254740993") || payload["kind"] != "object" {
		t.Fatal("whole upsert changed untouched JSON")
	}
	active.Generation++
	s.Consume(ui.Services{})
	s.Save(ui.Services{}, d)
	if writes.Load() != 4 || d.nativeReceipt.JSON != unknown || !d.HasDraft() {
		t.Fatal("generation change resolved unknown")
	}
	s.Close(d)
	if d.nativeReceipt.JSON != "" || d.runtimeLease != nil {
		t.Fatal("original close retained lease/cache")
	}
	lose.Store(false)
	d = s.OpenObject(2, object, handle.Capabilities())
	s.Load(ui.Services{}, d, false)
	wait(func() bool { return !d.loading })
	if d.err != "" || writes.Load() != 4 || d.page.Rows[0][slices.Index(d.page.Columns, "title")].Text != "unknown" {
		t.Fatal("explicit reopen replayed")
	}
	if !mode.bm25 && d.page.Rows[0][slices.Index(d.page.Columns, "vector")].Text != updatedVector {
		t.Fatal("whole upsert changed original vector")
	}
	evidence := map[string]any{"object": object, "preview": json.RawMessage(originalPreview), "success": json.RawMessage(success), "unknown": json.RawMessage(unknown), "native_original_ack": json.RawMessage(native), "native_after": read, "writes": writes.Load(), "cancel_no_write": true, "parked_original_preview": true, "parked_original_write": true, "insert_delete_confirmed": true, "original_receipt_copy_export": true, "generation_did_not_resolve": true, "explicit_reopen_no_replay": true, "native_desktop": false, "declared_json_preserved": true, "vector_type": vectorType, "vector_input": updatedVector, "typed_vector_edited": !mode.bm25, "typed_search": typedSearch}
	evidence["generated_mode"] = map[string]any{"array_type": mode.arrayType, "array_input": mode.updatedArray, "auto_id": mode.autoID, "bm25": mode.bm25}
	if mode.geometry {
		if d.page.Rows[0][slices.Index(d.page.Columns, "shape")].Text != "LINESTRING (0 0, 1 1, 2 2)" {
			t.Fatal("unknown write lost Geometry")
		}
		evidence["geometry_native_text_editor"] = true
		evidence["empty_geometry_converted"] = true
	}
	checkDefaults(false)
	if mode.defaults {
		evidence["native_defaults_reset"] = true
		evidence["null_empty_distinct"] = true
	}
	evidence["original_id"] = originalID
	evidence["updated_id"] = updatedID
	if mode.arrayType != "" && d.page.Rows[0][slices.Index(d.page.Columns, "items")].Text != mode.updatedArray {
		t.Fatal("unknown write lost array")
	}
	raw, e = json.MarshalIndent(evidence, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Evidence, evidenceLabel+".json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
