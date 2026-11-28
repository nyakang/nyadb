package objectworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func TestManticoreNativePublicDistributedSourcesAndDefinition(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	m := dbruntime.New()
	dbruntime.RegisterBuiltins(m, nil)
	defer m.Close()
	p := f.Profile(t, 9605)
	native, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	q, err := native.(contract.QueryProvider).ReserveQuery(9605)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) {
		t.Helper()
		if _, err := q.Execute(ctx, "Manticore", sql); err != nil {
			t.Fatal(err)
		}
	}
	name := fmt.Sprintf("nyadb_dist_sources96_%d", time.Now().UnixNano())
	table := name + "_dist"
	run("CREATE TABLE " + name + " (title text)")
	defer run("DROP TABLE " + name)
	run("CREATE TABLE " + table + " type='distributed' local='" + name + "' agent='127.0.0.1:9:absent'")
	defer run("DROP TABLE " + table)
	active := Session{ProfileID: p.ID, Generation: native.Generation(), Connected: true}
	s := New(Dependencies{Session: func() Session { return active }, SessionFor: func(int64) Session { return active }, Engine: func(int64) string { return "manticoresearch" }, MetadataFor: func(int64) (contract.MetadataProvider, error) { return native.(contract.MetadataProvider), nil }})
	defer s.CloseAll()
	d := s.OpenQualifiedStructure(9605, m.Namespace(p.ID, "Manticore").Object("table", table), "表")
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d) }, 1280, 800)
	s.Load(d, nil, false)
	until := time.Now().Add(20 * time.Second)
	for d.loading && time.Now().Before(until) {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	tt.Frame()
	if d.err != "" || d.data == nil || len(d.data.Columns) != 0 || d.data.Engine != "distributed" {
		t.Fatal(d.err)
	}
	for _, lang := range []string{"zh-Hans", "en"} {
		i18n.SetLocaleFunc(func() string { return lang })
		tt.SetLocale(lang)
		d.page = 0
		tt.Frame()
		if !tt.HasText(name) || !tt.HasText("127.0.0.1:9:absent") {
			t.Fatal(tt.Texts())
		}
		f.Screenshot(t, tt, lang+"-distributed-sources")
		if err := tt.Click(locales.Text("复制完整来源回执")); err != nil {
			t.Fatal(err)
		}
		var observation contract.NativeMetadataObservation
		if json.Unmarshal([]byte(tt.Clipboard()), &observation) != nil || len(observation.Result.Rows) != 2 {
			t.Fatal("original source copy")
		}
		if err := tt.Click(locales.Text("原生定义")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		f.Screenshot(t, tt, lang+"-distributed-definition")
	}
	f.Evidence(t, "public-distributed-structure.json", d.data)
}
