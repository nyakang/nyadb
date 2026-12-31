package shell

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	nebula "github.com/vesoft-inc/nebula-go/v3"
)

func TestQueryBeforeConnectionPreservesEngineNamespace(t *testing.T) {
	for _, kind := range []connections.Kind{connections.Ignite, connections.Ignite3, connections.Hive, connections.Spark, connections.Kyuubi, connections.Impala, connections.NebulaGraph, connections.Exasol} {
		t.Run(string(kind), func(t *testing.T) {
			s, tt, profiles, _ := profileTestState(t)
			p, _ := connections.Defaults(kind)
			p.Name = string(kind)
			p.Database = "Original"
			saved, err := profiles.Create(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			s.loadProfiles()
			s.selectProfileByName(saved.Name)
			s.openQuery()
			tt.Frame()
			tab := s.currentTab()
			if tab.query == nil || tab.query.ProfileID() != saved.ID || s.runtime.IsConnected(saved.ID) {
				t.Fatal("query lost profile or implicitly connected")
			}
			want := contract.NamespaceRef{ProfileID: saved.ID, Catalog: p.Database, Schema: "selected"}
			if kind == connections.NebulaGraph {
				want.Catalog, want.Schema = "selected", ""
				if _, ok := tt.Find("nGQL 编辑器"); !ok || !strings.HasPrefix(tab.title, "nGQL ") {
					t.Fatal("wrong graph editor")
				}
			}
			if got := s.sqlNamespace(saved.ID, "selected"); got != want {
				t.Fatalf("namespace: got %+v want %+v", got, want)
			}
		})
	}
}

func TestNebulaNativeNavigatorStructureAndQuery(t *testing.T) {
	if os.Getenv("NYADB_NEBULA_IT") != "1" {
		t.Skip("requires dedicated graphd 3.8")
	}
	space := fmt.Sprintf("nyadb_ui_%d", time.Now().UnixNano())
	conf := nebula.GetDefaultConf()
	conf.MinConnPoolSize, conf.MaxConnPoolSize = 1, 1
	pool, err := nebula.NewConnectionPool([]nebula.HostAddress{{Host: "127.0.0.1", Port: 9669}}, conf, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	admin, err := pool.GetSession("root", "nebula")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Release()
	exec := func(source string) error {
		r, e := admin.Execute(source)
		if e != nil {
			return e
		}
		if !r.IsSucceed() {
			return fmt.Errorf("graphd: %s", r.GetErrorMsg())
		}
		return nil
	}
	if err := exec("CREATE SPACE " + space + "(partition_num=1,replica_factor=1,vid_type=INT64)"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := exec("DROP SPACE " + space); err != nil {
			t.Error(err)
		}
	}()
	wait := func(ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			if ready() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("graphd operation timed out")
	}
	wait(func() bool { return exec("USE "+space) == nil })
	if err := exec("CREATE TAG person(name string); CREATE EDGE knows(score int)"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return exec("DESCRIBE TAG person; DESCRIBE EDGE knows") == nil })
	s, _, profiles, _ := profileTestState(t)
	defer s.CloseMySQLSessions()
	p, _ := connections.Defaults(connections.NebulaGraph)
	p.Name, p.Host, p.Database = "NebulaGraph UI", "127.0.0.1", space
	p, err = profiles.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	s.loadProfiles()
	s.selectProfileByName(p.Name)
	var services ui.Services
	tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1400, 950)
	s.sessions.Current().Password = "nebula"
	s.startMySQLSession(services)
	wait(func() bool { tt.Frame(); return s.sessions.StatusFor(p.ID) != "连接中" })
	if !s.runtime.IsConnected(p.ID) {
		t.Fatal(s.sessions.Current().Error)
	}
	s.openMySQLDatabase(services, space, true)
	wait(func() bool { tt.Frame(); return s.sessions.Current().Pending == "" })
	objects := s.sessions.Current().Cache[space]
	if len(objects) != 2 {
		t.Fatalf("missing tag/edge: %+v %v", objects, s.sessions.Current().Errors)
	}
	for _, item := range objects {
		s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: space, Object: item.Name, Category: item.Kind})
		doc := s.currentTab().object
		if doc == nil || doc.Object() != item.Ref {
			t.Fatalf("lost graph object %+v", item.Ref)
		}
		wait(func() bool { tt.Frame(); return !doc.Loading() })
		if doc.Data() == nil || !strings.Contains(doc.Data().Definition, "CREATE "+strings.ToUpper(item.Ref.Kind)) || len(doc.Data().Columns) != 1 {
			t.Fatalf("structure: %s %+v", doc.Error(), doc.Data())
		}
		if err := tt.Click("定义"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasText(doc.Data().Definition) {
			t.Fatal("native definition missing from UI")
		}
		if dir := os.Getenv("NYADB_NEBULA_EVIDENCE"); dir != "" {
			writeDomainCapture(t, dir, "nebula-"+item.Ref.Kind, tt)
		}
	}
	s.openQuery()
	q := s.currentTab().query
	if q == nil || q.ProfileID() != p.ID || q.Database() != space {
		t.Fatal("lost space")
	}
	wait(func() bool { tt.Frame(); return !q.Preparing() })
	q.Editor.Buffer.Set("SHOW TAGS")
	tt.Frame()
	if err := tt.Click("运行当前或选中 nGQL"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { tt.Frame(); return !q.Loading() })
	r := q.Result()
	if r == nil || r.Graph == nil || len(r.Sets) != 1 || len(r.Sets[0].Rows) != 1 || r.Sets[0].Columns[0].DatabaseType != "NebulaGraph native value" || r.Sets[0].Rows[0][0].Text != "person" {
		t.Fatalf("graph query: %v %v", q.Error(), r)
	}
	if dir := os.Getenv("NYADB_NEBULA_EVIDENCE"); dir != "" {
		writeDomainCapture(t, dir, "nebula-query", tt)
	}
}
