package objectworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/influxdb3"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestInfluxDB3NativeReadOnlyStructureIdentityAndLifecycle(t *testing.T) {
	if os.Getenv("NYADB_INFLUXDB3_IT") != "1" {
		t.Skip("owned native fixture required")
	}
	handle, e := influxdb3.OpenScopedSession(context.Background(), 1505, connections.InfluxDB3Config{Endpoint: os.Getenv("NYADB_INFLUX3_HTTP_ENDPOINT"), Database: "data149", Auth: "token"}, os.Getenv("NYADB_INFLUX3_HTTP_TOKEN"))
	if e != nil {
		t.Fatal(e)
	}
	defer handle.Close()
	active := Session{ProfileID: 1505, Generation: 1, Connected: true}
	state := New(Dependencies{Session: func() Session { return active }, SessionFor: func(id int64) Session {
		return Session{ProfileID: id, Generation: active.Generation, Connected: handle.Alive()}
	}, Engine: func(int64) string { return "influxdb3" }, Capabilities: func(int64) contract.Capabilities { return handle.Capabilities() }, MetadataFor: func(id int64) (contract.MetadataProvider, error) {
		if id != 1505 {
			return nil, contract.ErrRevoked
		}
		return handle, nil
	}, NamespaceLabel: func(n contract.NamespaceRef) string { return n.Catalog }})
	defer state.CloseAll()
	original := handle.Namespace("data149").Object("table", "cpu")
	d := state.OpenQualifiedStructure(15050, original, "表")
	wait := func() {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for d.Loading() && time.Now().Before(until) {
			state.Consume(ui.Services{})
			time.Sleep(time.Millisecond)
		}
		if d.Loading() || d.Error() != "" {
			t.Fatal("native structure", d.Error())
		}
	}
	state.Load(d, nil, false)
	wait()
	if d.object != original || d.Data() == nil || d.Data().Object != original || len(d.Data().Columns) != 6 || state.CanEditDesign(d) {
		t.Fatal("original qualified metadata lost")
	}
	for _, c := range d.Data().Columns {
		if c.Key != "" {
			t.Fatal("time inferred unique")
		}
	}
	first := d.Data()
	state.Load(d, nil, true)
	active.ProfileID = 999
	until := time.Now().Add(30 * time.Second)
	for len(d.results) == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if len(d.results) != 1 {
		t.Fatal("parked structure missing")
	}
	state.Consume(ui.Services{})
	if !d.Loading() || d.Data() != first {
		t.Fatal("parked metadata consumed")
	}
	active.ProfileID = 1505
	wait()
	first = d.Data()
	state.Load(d, nil, true)
	active.Generation++
	until = time.Now().Add(30 * time.Second)
	for d.Loading() && time.Now().Before(until) {
		state.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	if d.Loading() || d.Data() != first || d.Error() == "" {
		t.Fatal("stale generation replaced metadata")
	}
	active.Generation = 1
	state.Load(d, nil, true)
	wait()
	defer i18n.SetLocaleFunc(nil)
	for _, lang := range []string{"en", "zh-Hans"} {
		i18n.SetLocaleFunc(func() string { return lang })
		for _, size := range [][2]int{{1280, 800}, {720, 520}} {
			tester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); state.Consume(c.Services()); state.View(c, d) }, size[0], size[1])
			tester.Frame()
			if !tester.HasText(locales.Text("只读")) || !tester.HasText("time") || tester.HasText(locales.Text("编辑表结构")) || tester.HasText(locales.Text("索引")) || tester.HasText(locales.Text("生成字段")) {
				t.Fatal("unsupported relational controls exposed")
			}
			path := filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), fmt.Sprintf("native150-structure-%s-%d.png", lang, size[0]))
			f, e := os.Create(path)
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(f, tester.Image())
			f.Close()
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	raw, e := json.MarshalIndent(map[string]any{"structure": d.Data(), "parked_retained": true, "generation_preserves_original": true, "native_desktop": false}, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(os.Getenv("NYADB_INFLUX3_EVIDENCE"), "native150-structure.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
	state.Load(d, nil, true)
	state.Close(d)
	if d.Data() != nil || d.results != nil || len(state.documents) != 0 {
		t.Fatal("closed structure retained work")
	}
}
