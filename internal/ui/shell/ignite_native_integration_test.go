package shell

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/engines"
	"github.com/nyakang/nyadb/internal/ui/navigation"
)

func TestIgniteV2RealGrid(t *testing.T) {
	if os.Getenv("NYADB_IGNITE_IT") != "1" {
		t.Skip("requires isolated Ignite 2 with PUBLIC cache")
	}
	igniteNativeGrid(t, connections.Ignite)
}
func TestIgniteV3RealGrid(t *testing.T) {
	if os.Getenv("NYADB_IGNITE3_IT") != "1" {
		t.Skip("requires isolated Ignite 3")
	}
	igniteNativeGrid(t, connections.Ignite3)
}
func igniteNativeGrid(t *testing.T, kind connections.Kind) {
	ctx := context.Background()
	s, _, profiles, _ := profileTestState(t)
	defer s.CloseMySQLSessions()
	p, _ := connections.Defaults(kind)
	p.Name, p.Host = string(kind)+" UI", "127.0.0.1"
	p, err := profiles.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := engines.OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	q, err := fixture.(contract.QueryProvider).ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, "PUBLIC", sql)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	table := fmt.Sprintf("NYAGRID%d", time.Now().UnixNano())
	run("CREATE TABLE " + table + " (Z INT, LABEL VARCHAR, A INT, PRIMARY KEY(A,Z))")
	defer run("DROP TABLE " + table)
	run("INSERT INTO " + table + " VALUES(-300000,'before',1)")
	s.loadProfiles()
	s.selectProfileByName(p.Name)
	var services ui.Services
	tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1400, 950)
	wait := func(ready func() bool) {
		t.Helper()
		until := time.Now().Add(40 * time.Second)
		for time.Now().Before(until) {
			tt.Frame()
			if ready() {
				tt.Frame()
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal("Ignite UI timeout")
	}
	if err := tt.Click("连接所选数据库"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	if !s.runtime.IsConnected(p.ID) {
		t.Fatal(s.sessions.Current().Error)
	}
	s.openMySQLDatabase(services, "PUBLIC", true)
	wait(func() bool { return s.sessions.Current().Pending == "" })
	s.submitNavigation(services, navigation.Node{Kind: "object", ProfileID: p.ID, Database: "PUBLIC", Object: table, Category: "表"})
	tab := s.currentTab()
	if tab == nil || tab.data == nil {
		t.Fatal("grid missing")
	}
	d := tab.data
	wait(func() bool { return !d.Busy() })
	if d.Page() == nil || !d.Page().LiveRead || !d.Page().StableOrder || len(d.Page().Rows) != 1 || d.Page().RowRefs[0] == nil || len(d.Page().RowRefs[0].Columns) != 2 || d.Page().Rows[0][0].Value.Text != "-300000" {
		t.Fatal("composite key missing", d.Error())
	}
	if p := d.Page(); p.Editable == nil || !*p.Editable || p.RowSnapshots[0] == nil || p.Rows[0][1].Value.Text != "before" {
		t.Fatalf("unexpected initial grid state: columns=%v types=%v value=%v snapshot=%v", p.Columns, p.ColumnKinds, p.Rows[0][1].Value, p.RowSnapshots[0])
	}
	// Keep the single draft pending until the explicit Save action. Without
	// this choice a row change in the grid triggers its own asynchronous save.
	if err := tt.Click("批量编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	s.dataWorkspace.EditCell(services, d, 0, "LABEL", contract.Cell{Kind: contract.Text, Text: "after 中文"})
	tt.Frame()
	if !d.HasDraft() {
		t.Fatal("edit blocked")
	}
	if err := tt.Click("保存数据更改"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !d.Busy() })
	if d.HasDraft() || d.Page() == nil || d.Page().Rows[0][1].Value.Text != "after 中文" {
		t.Fatal("save or refresh", d.Error())
	}
	if got := run("SELECT LABEL FROM " + table).Sets[0].Rows[0][0].Text; got != "after 中文" {
		t.Fatal("independent readback", got)
	}
	if dir := os.Getenv("NYADB_IGNITE_EVIDENCE"); dir != "" {
		writeDomainCapture(t, dir, string(kind)+"-edited", tt)
	}
	s.dataWorkspace.EditCell(services, d, 0, "LABEL", contract.Cell{Kind: contract.Text, Text: "stale"})
	run("UPDATE " + table + " SET LABEL='other session' WHERE Z=-300000 AND A=1")
	tt.Frame()
	if err := tt.Click("保存数据更改"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !d.Busy() })
	if !d.HasDraft() || run("SELECT LABEL FROM " + table).Sets[0].Rows[0][0].Text != "other session" {
		t.Fatal("stale draft overwrote external change")
	}
	if dir := os.Getenv("NYADB_IGNITE_EVIDENCE"); dir != "" {
		writeDomainCapture(t, dir, string(kind)+"-conflict", tt)
	}
	if err := tt.Click("取消数据更改"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if d.HasDraft() {
		t.Fatal("conflict draft could not be discarded")
	}
	s.disconnectMySQLProfile(p.ID)
	if d.Page() != nil {
		t.Fatal("grid retained after disconnect")
	}
}
