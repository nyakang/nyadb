package access

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

func TestAccessManagedFiles(t *testing.T) {
	if os.Getenv("NYADB_ACCESS_IT") != "1" {
		t.Skip("requires local Access package, Jackcess fixture jars and JDK 21")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	store, err := driverstore.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	digest := os.Getenv("NYADB_ACCESS_SHA256")
	pkg, err := os.Open(os.Getenv("NYADB_ACCESS_PACKAGE"))
	if err != nil {
		t.Fatal(err)
	}
	defer pkg.Close()
	m, err := store.Install(ctx, pkg, digest)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := store.RemovePinned(ctx, "access", m.Version, digest); err != nil {
			t.Error("leaked package", err)
		}
	}()
	classes := t.TempDir()
	jars := filepath.Join(os.Getenv("NYADB_ACCESS_JARS"), "*")
	if out, err := exec.CommandContext(ctx, "javac", "-encoding", "UTF-8", "-cp", jars, "-d", classes, "testdata/AccessFixture.java").CombinedOutput(); err != nil {
		t.Fatalf("Jackcess fixture compilation: %v %s", err, out)
	}
	for _, format := range []string{"V2000", "V2003", "V2007", "V2010", "V2016", "V2019"} {
		t.Run(format, func(t *testing.T) {
			ext := ".accdb"
			if format < "V2007" {
				ext = ".mdb"
			}
			path := filepath.Join(t.TempDir(), "资料 file"+ext)
			fixture := func(args ...string) {
				t.Helper()
				cmd := []string{"-cp", classes + string(os.PathListSeparator) + jars, "AccessFixture", format, path}
				if out, err := exec.CommandContext(ctx, "java", append(cmd, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("fixture: %v %s", err, out)
				}
			}
			cfg := connections.AccessManagedConfig{Path: path, DriverVersion: m.Version, DriverSHA256: digest, ConnectTimeoutSeconds: 120, QueryTimeoutSeconds: 15}
			provider := Provider{Store: store}
			if s, err := provider.OpenManaged(ctx, 3, cfg, ""); err == nil {
				s.Close()
				t.Fatal("created missing file")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("missing file created")
			}
			fixture()
			open := func() *Session {
				t.Helper()
				s, err := provider.OpenManaged(ctx, 3, cfg, "")
				if err != nil {
					t.Fatal("open", err)
				}
				return s
			}
			s := open()
			defer s.Close()
			alias := cfg
			alias.Path = filepath.Join(filepath.Dir(path), "alias"+ext)
			if err := os.Link(path, alias.Path); err != nil {
				t.Fatal(err)
			}
			if duplicate, err := provider.OpenManaged(ctx, 4, alias, ""); !errors.Is(err, driverstore.ErrBusy) {
				if duplicate != nil {
					duplicate.Close()
				}
				t.Fatal("duplicate cache through hard link", err)
			}
			if err := store.RemovePinned(ctx, "access", m.Version, digest); !errors.Is(err, driverstore.ErrBusy) {
				t.Fatal("active package", err)
			}
			n := contract.NamespaceRef{ProfileID: 3, Catalog: filepath.Base(path)}
			items, err := s.Browse(ctx, n)
			if err != nil || len(items) != 1 || items[0].Ref != n.Object("table", "Records") {
				t.Fatal("catalog", items, err)
			}
			meta, err := s.TableMetadata(ctx, items[0].Ref)
			if err != nil || len(meta.Columns) != 2 || meta.Columns[0].Key != "PRI" || meta.Columns[1].Name != "Label" || len(meta.Indexes) != 1 || !meta.Indexes[0].Unique || !strings.Contains(meta.Definition, "Records") {
				t.Fatal("metadata", meta, err)
			}
			q, err := s.ReserveQuery(1)
			if err != nil {
				t.Fatal(err)
			}
			defer q.Release()
			if err := q.Preconnect(ctx); err != nil {
				t.Fatal("pin", err)
			}
			if _, err = q.Execute(ctx, "other", "DELETE FROM Records"); !errors.Is(err, connections.ErrInvalid) {
				t.Fatal("foreign file", err)
			}
			if _, err = s.Browse(ctx, contract.NamespaceRef{ProfileID: 9, Catalog: n.Catalog}); !errors.Is(err, connections.ErrInvalid) {
				t.Fatal("foreign profile", err)
			}
			r, err := q.Execute(ctx, n.Catalog, "SELECT * FROM [Records];UPDATE [Records] SET [Label]='保存;O''Reilly' WHERE [ID]=1;SELECT * FROM [Records]")
			if err != nil || len(r.Steps) != 3 || r.AffectedRows != 1 || len(r.Sets) != 2 || len(r.Sets[0].Rows) != 1 || r.Sets[0].Rows[0][0].Kind != contract.Integer || r.Sets[0].Rows[0][1].Text != "原始值" || len(r.Sets[1].Rows) != 1 || r.Sets[1].Rows[0][1].Text != "保存;O'Reilly" {
				t.Fatal("query and write", err, r.Steps, len(r.Sets), r.AffectedRows)
			}
			files, ok := q.(contract.QueryFileLease)
			if !ok {
				t.Fatal("SQL file support missing")
			}
			if _, err = files.ExecuteFile(ctx, "other", strings.NewReader("DELETE FROM [Records]")); !errors.Is(err, connections.ErrInvalid) {
				t.Fatal("foreign file target", err)
			}
			results, err := files.ExecuteFile(ctx, n.Catalog, strings.NewReader("\ufeffSELECT [ID] FROM [Records]; SELECT [Label] FROM [Records];"))
			if err != nil || len(results.Sets) != 2 || len(results.Sets[1].Rows) != 1 || results.Sets[1].Rows[0][0].Text != "保存;O'Reilly" {
				t.Fatal("script results", err)
			}
			testGrid(t, ctx, s, q, n)
			failed, err := q.Execute(ctx, "", "SELECT * FROM [NoSuchTable];DELETE FROM [Records]")
			if err == nil || len(failed.Steps) != 2 || failed.Steps[1].State != "not_started" {
				t.Fatal("failure boundary", err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := q.Execute(ctx, "", "DELETE FROM [Records]"); !errors.Is(err, contract.ErrRevoked) {
				t.Fatal("stale document", err)
			}
			fixture("保存;O'Reilly")
			recovered := open()
			defer recovered.Close()
			fresh, err := recovered.ReserveQuery(1)
			if err != nil {
				t.Fatal(err)
			}
			defer fresh.Release()
			read, err := fresh.Execute(ctx, n.Catalog, "SELECT [Label] FROM [Records]")
			if err != nil || len(read.Sets) != 1 || len(read.Sets[0].Rows) != 1 || read.Sets[0].Rows[0][0].Text != "保存;O'Reilly" {
				t.Fatal("reopen", err)
			}
			if err := os.Rename(path, path+".moved"); err != nil {
				t.Fatal(err)
			}
			if _, err := fresh.Execute(ctx, n.Catalog, "DELETE FROM [Records]"); !errors.Is(err, contract.ErrRevoked) {
				t.Fatal("missing file", err)
			}
			fixture()
			if _, err := fresh.Execute(ctx, n.Catalog, "DELETE FROM [Records]"); !errors.Is(err, contract.ErrRevoked) {
				t.Fatal("replaced file", err)
			}
			if _, err := fresh.(contract.QueryFileLease).ExecuteFile(ctx, n.Catalog, strings.NewReader("DELETE FROM [Records]")); !errors.Is(err, contract.ErrRevoked) {
				t.Fatal("script accepted replacement file", err)
			}
			if err := recovered.Close(); err != nil {
				t.Fatal(err)
			}
			fixture("原始值")
		})
	}
}

func testGrid(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, n contract.NamespaceRef) {
	t.Helper()
	r := contract.ComposeData(s)
	if r.AdvancedLoader == nil || r.Count == nil || r.Saver == nil {
		t.Fatal("grid capabilities")
	}
	_, err := q.Execute(ctx, n.Catalog, "INSERT INTO [Records] ([ID],[Label]) VALUES (-2,NULL);INSERT INTO [Records] ([ID],[Label]) VALUES (3,'other')")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, e := q.Execute(ctx, n.Catalog, "DELETE FROM [Records] WHERE [ID]<>1"); e != nil {
			t.Error(e)
		}
	}()
	count, err := r.Count(ctx, n.ProfileID, n.Catalog, "Records")
	if err != nil || count != 3 {
		t.Fatal("count", count, err)
	}
	o := n.Object("table", "Records")
	load := func(opt contract.DataOptions) *contract.DataPage {
		t.Helper()
		p, e := r.AdvancedLoader(ctx, n.ProfileID, n.Catalog, "Records", opt)
		if e != nil || p.Object != o || !p.StableOrder || !p.LiveRead || p.Editable == nil || !*p.Editable {
			t.Fatal("page", e)
		}
		return p
	}
	p := load(contract.DataOptions{Object: o, Limit: 1})
	if !p.HasMore || len(p.Rows) != 1 || p.Rows[0][0].Value.Text != "-2" || !p.Rows[0][1].Null {
		t.Fatal("first row", p.Rows)
	}
	p = load(contract.DataOptions{Object: o, Limit: 2, Offset: 1, SortColumn: "ID", SortDescending: true})
	if p.HasMore || len(p.Rows) != 2 || p.Rows[0][0].Value.Text != "1" || p.Rows[1][0].Value.Text != "-2" {
		t.Fatal("descending", p.Rows)
	}
	p = load(contract.DataOptions{Object: o, Limit: 2, FilterColumn: "Label", FilterMode: "equal", FilterValue: "保存;O'Reilly"})
	if len(p.Rows) != 1 || p.Rows[0][0].Value.Text != "1" || strings.Contains(p.QuerySQL, "Reilly") {
		t.Fatal("quoted filter", p.Rows)
	}
	p = load(contract.DataOptions{Object: o, Limit: 2, FilterColumn: "ID", FilterMode: "greater", FilterValue: "0"})
	if len(p.Rows) != 2 || p.Rows[1][0].Value.Text != "3" {
		t.Fatal("integer filter", p.Rows)
	}
	save := func(edits ...contract.DataEdit) {
		t.Helper()
		result, err := r.Saver(ctx, n.ProfileID, n.Catalog, "Records", edits)
		if err != nil || !result.CommitConfirmed || !result.RefreshRequired || result.Applied != len(edits) || result.NativeJSON == "" {
			t.Fatal("save", err, result)
		}
	}
	p = load(contract.DataOptions{Object: o, Limit: 10})
	if p.RowSnapshots[0] == nil || contract.DataColumnEditAllowed(p, "ID", "update") {
		t.Fatal("missing protected identity")
	}
	update := contract.DataEdit{Kind: "update", Original: p.RowSnapshots[0], Values: map[string]contract.DataValue{"Label": {Kind: contract.Text, Text: "中'文;abc"}}}
	insert := contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Kind: contract.Integer, Text: "7"}, "Label": {Kind: contract.Null, Null: true}}}
	save(update, insert)
	p = load(contract.DataOptions{Object: o, Limit: 10})
	if len(p.Rows) != 4 || p.Rows[0][1].Value.Text != "中'文;abc" || !p.Rows[3][1].Null {
		t.Fatal("batch changes", p.Rows)
	}
	remove := contract.DataEdit{Kind: "delete", Original: p.RowSnapshots[3]}
	update.Original = p.RowSnapshots[0]
	update.Values = map[string]contract.DataValue{"Label": {Kind: contract.Null, Null: true}}
	if _, err := q.Execute(ctx, n.Catalog, "UPDATE [Records] SET [Label]='中''文;ABC' WHERE [ID]=-2"); err != nil {
		t.Fatal(err)
	}
	result, err := r.Saver(ctx, n.ProfileID, n.Catalog, "Records", []contract.DataEdit{remove, update})
	if !errors.Is(err, contract.ErrDataConflict) || result.CommitConfirmed || result.CommitUncertain || result.Applied != 0 {
		t.Fatal("stale batch", err, result)
	}
	p = load(contract.DataOptions{Object: o, Limit: 10})
	if len(p.Rows) != 4 || p.Rows[0][1].Value.Text != "中'文;ABC" {
		t.Fatal("failed rollback", p.Rows)
	}
	update.Original = p.RowSnapshots[0]
	save(update, remove)
	p = load(contract.DataOptions{Object: o, Limit: 10})
	if len(p.Rows) != 3 || !p.Rows[0][1].Null {
		t.Fatal("delete or null", p.Rows)
	}
	for _, invalid := range []contract.DataEdit{
		{Kind: "update", Original: p.RowSnapshots[0], Values: map[string]contract.DataValue{"ID": {Text: "5"}}},
		{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Text: "2147483648"}}},
		{Kind: "insert", Values: map[string]contract.DataValue{"Label": {Text: strings.Repeat("文", 256)}}},
	} {
		if _, err := r.Saver(ctx, n.ProfileID, n.Catalog, "Records", []contract.DataEdit{invalid}); err == nil {
			t.Fatal("unsafe edit accepted")
		}
	}
	if _, err := q.Execute(ctx, n.Catalog, "CREATE TABLE [AutoItems] ([ID] COUNTER PRIMARY KEY, [Label] TEXT(40))"); err != nil {
		t.Fatal("autonumber fixture", err)
	}
	auto, err := r.AdvancedLoader(ctx, n.ProfileID, n.Catalog, "AutoItems", contract.DataOptions{Limit: 1, Object: n.Object("table", "AutoItems")})
	if err != nil || auto.Editable == nil || *auto.Editable {
		t.Fatal("AutoNumber incorrectly allowed", err)
	}
	if _, err := r.Saver(ctx, n.ProfileID, n.Catalog, "AutoItems", []contract.DataEdit{insert}); !errors.Is(err, contract.ErrDataReadOnly) {
		t.Fatal("generated primary key", err)
	}
	for _, bad := range []contract.DataOptions{
		{Object: n.Object("view", "Records"), Limit: 1},
		{Object: o, Limit: 1, FilterColumn: "ID", FilterMode: "equal", FilterValue: "1 OR 1=1"},
		{Object: o, Limit: 1, SortColumn: "ID] DESC"},
		{Object: o, Limit: contract.DataMaxPageSize + 1},
	} {
		if _, e := r.AdvancedLoader(ctx, n.ProfileID, n.Catalog, "Records", bad); e == nil {
			t.Fatal("invalid grid request")
		}
	}
}
