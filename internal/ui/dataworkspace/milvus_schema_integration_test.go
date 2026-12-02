package dataworkspace

import (
	"context"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/milvus"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestMilvusSchemaSharedGrid(t *testing.T) {
	if os.Getenv("NYADB_MILVUS_SCHEMA_IT") != "1" {
		t.Skip("owned native schema fixture required")
	}
	t.Run("geometry", func(t *testing.T) {
		milvusWriteSharedGridScenario(t, "schemaui171_geometry", "schema171-ui-geometry", "FloatVector", 2, "[1,0]", "[0,1]", "[1,0]", milvusGeneratedScenario{geometry: true})
	})
	t.Run("defaults", func(t *testing.T) {
		milvusWriteSharedGridScenario(t, "schemaui171_defaults", "schema171-ui-defaults", "FloatVector", 2, "[1,0]", "[0,1]", "[1,0]", milvusGeneratedScenario{defaults: true})
	})
}

func milvusUnsupportedGeometryGrid(t *testing.T, cfg connections.MilvusConfig, password, evidence, database string) {
	t.Helper()
	handle, e := milvus.OpenScopedSession(context.Background(), 171, cfg, password)
	if e != nil {
		t.Fatal(e)
	}
	defer handle.Close()
	runtime := contract.ComposeData(handle)
	s := New(Dependencies{Session: func() Session { return Session{ProfileID: 171, Generation: 1, Connected: true} }, RuntimeFor: func(int64) Runtime { return runtime }})
	defer s.CloseAll()
	object := handle.Namespace(database).Object("table", "entities")
	d := s.OpenObject(1, object, handle.Capabilities())
	s.Load(ui.Services{}, d, false)
	deadline := time.Now().Add(30 * time.Second)
	for d.loading && time.Now().Before(deadline) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	if d.loading || d.err == "" || d.page != nil || d.nativeReadFailure.JSON == "" {
		t.Fatal("unsupported native Geometry became an empty/successful grid", d.err)
	}
	var original struct{ Requests []milvus.Receipt }
	if json.Unmarshal([]byte(d.nativeReadFailure.JSON), &original) != nil {
		t.Fatal("original read failure JSON")
	}
	found := false
	for _, r := range original.Requests {
		var body struct{ Code int64 }
		if json.Unmarshal(r.Body, &body) == nil && body.Code == 65535 {
			found = true
		}
	}
	if !found {
		t.Fatal("original unsupported Geometry error missing")
	}
	locale := "zh-Hans"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	for _, language := range []string{"en", "zh-Hans"} {
		locale = language
		for _, size := range [][2]int{{1280, 800}, {720, 520}} {
			tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.View(c, d); s.Modals(c) }, size[0], size[1])
			tt.SetLocale(language)
			tt.Frame()
			// Resolve expected text using the requested locale, independently of
			// the global locale binding used by the actual application view.
			expected := locales.In(language).NativeDataReadFailureReceipt()
			if !tt.HasText(expected) {
				t.Fatal("native failure receipt locale missing", language)
			}
			if e := tt.Click(expected); e != nil {
				t.Fatal(e)
			}
			tt.Frame()
			if e := tt.Click(locales.Text("复制完整回执")); e != nil || tt.Clipboard() != d.nativeReadFailure.JSON {
				t.Fatal("complete original failure receipt copy", e)
			}
			if e := tt.Click(locales.Text("关闭")); e != nil {
				t.Fatal(e)
			}
			tt.Frame()
			file, e := os.Create(filepath.Join(evidence, "schema171-ui-geometry-"+language+"-"+strconv.Itoa(size[0])+"-unsupported.png"))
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
	raw, e := json.MarshalIndent(map[string]any{"unsupported": true, "object": object, "error": d.err, "native_read_receipt": d.nativeReadFailure.JSON, "native_desktop": false}, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(evidence, "schema171-ui-geometry.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	s.Close(d)
}
