package connectioneditor

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

func TestBasicProfileEditorDatabaseAndTLS(t *testing.T) {
	for _, kind := range []connections.Kind{connections.Ignite, connections.Ignite3, connections.Hive, connections.Spark, connections.Kyuubi, connections.Impala, connections.NebulaGraph, connections.Exasol} {
		t.Run(string(kind), func(t *testing.T) {
			s, _, service, _ := profileTestState(t)
			if err := s.OpenNew(kind, ""); err != nil {
				t.Fatal(err)
			}
			s.connectionDraft.Name = string(kind)
			tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.State.View(c, 900, 700) }, 900, 700)
			if _, ok := tt.Find("初始数据库"); !ok {
				t.Fatal("missing database input")
			}
			s.connectionDraft.Database = "test_space"
			if err := tt.Click("SSL"); err != nil {
				t.Fatal(err)
			}
			product, _ := connections.Describe(kind)
			if _, ok := tt.Find(product.Label + " TLS 模式"); !ok {
				t.Fatal("missing TLS control")
			}
			s.connectionDraft.TLSMode = "verify-full"
			s.Save()
			profiles, err := service.List(context.Background())
			if err != nil || len(profiles) != 1 || s.Error() != "" {
				t.Fatal("profile save", err, s.Error())
			}
			s.OpenProfile(profiles[0])
			if s.connectionDraft.Kind != kind || s.connectionDraft.Database != "test_space" || s.connectionDraft.TLSMode != "verify-full" {
				t.Fatal("reopened draft lost settings")
			}
		})
	}
}
