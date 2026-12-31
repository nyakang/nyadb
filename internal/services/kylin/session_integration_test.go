package kylin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
)

func TestKylinProjectSession(t *testing.T) {
	if os.Getenv("NYADB_KYLIN_IT") != "1" {
		t.Skip("requires isolated Apache Kylin with learn_kylin sample")
	}
	dir := os.Getenv("NYADB_KYLIN_FIXTURE")
	secret, err := os.ReadFile(filepath.Join(dir, "password"))
	if err != nil || len(secret) == 0 {
		t.Fatal("fixture credentials")
	}
	password := strings.TrimSpace(string(secret))
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	uri, err := connections.ParseURI("jdbc:kylin://127.0.0.1:7070/learn_kylin")
	if err != nil {
		t.Fatal(err)
	}
	p := uri.Profile
	p.ID = 73
	root := t.TempDir()
	store, err := driverstore.New(root)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := store.Import(ctx, driverstore.Product{Key: "kylin", Runtime: "java", MainClass: MainClass}, filepath.Join(dir, "kylin.zip"))
	if err != nil {
		t.Fatal(err)
	}
	a := &p.KylinOptions
	a.DriverDirectory, a.DriverVersion, a.DriverSHA256 = root, pin.Version, pin.SHA256
	a.ConnectTimeoutSeconds, a.QueryTimeoutSeconds = 90, 60
	provider := Provider{}
	raw, err := provider.Open(ctx, p, password)
	if err != nil {
		t.Fatal("open", err)
	}
	defer raw.Close()
	s := raw.(*Session)
	if s.Catalog() != "learn_kylin" || s.Capabilities().EditableTables {
		t.Fatal("project or capabilities")
	}
	ns, err := s.Namespaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, n := range ns {
		if n.Label == "SSB" && n.Ref == s.Namespace("SSB") {
			found = true
		}
	}
	if !found {
		t.Fatal("schema identity", ns)
	}
	objects, err := s.Browse(ctx, s.Namespace("SSB"))
	if err != nil || len(objects) != 5 {
		t.Fatal("sample project objects", err)
	}
	for _, obj := range objects {
		structure, e := s.TableMetadata(ctx, obj.Ref)
		if e != nil || structure.Object != obj.Ref || len(structure.Columns) == 0 || structure.Editable {
			t.Fatal("sample object", obj.Name, e)
		}
	}
	o := s.Namespace("SSB").Object("table", "CUSTOMER")
	meta, err := s.TableMetadata(ctx, o)
	if err != nil || meta.Object != o || len(meta.Columns) != 8 || meta.Columns[0].Name != "C_CUSTKEY" || meta.Columns[1].Name != "C_NAME" || meta.Editable {
		t.Fatal("columns", err)
	}
	wrong := o
	wrong.Catalog = "foreign"
	if _, err = s.TableMetadata(ctx, wrong); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("foreign project")
	}
	q, err := s.ReserveQuery(1)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	file, ok := q.(contract.QueryFileLease)
	if !ok {
		t.Fatal("file execution unavailable")
	}
	r, err := file.ExecuteFile(ctx, "SSB", strings.NewReader("\ufeffSELECT 1; SELECT C_CUSTKEY,C_NAME FROM SSB.CUSTOMER WHERE C_CUSTKEY=1;"))
	if err != nil || len(r.Sets) != 2 || len(r.Sets[1].Rows) != 1 || r.Sets[1].Rows[0][0].Text != "1" || r.Sets[1].Rows[0][1].Text == "" {
		t.Fatal("script", err)
	}
	label := r.Sets[1].Rows[0][1].Text
	failed, err := q.Execute(ctx, "SSB", "SELECT * FROM SSB.NYA_DOES_NOT_EXIST; SELECT 42")
	if err == nil || len(failed.Steps) != 2 || failed.Steps[1].State != "not_started" {
		t.Fatal("script error boundary", err)
	}
	if _, err = q.Execute(ctx, "SSB", "SELECT 1"); err != nil {
		t.Fatal("after error", err)
	}
	reads := s.DataReads()
	opt := contract.DataOptions{Object: o, Limit: 1, SortColumn: "C_CUSTKEY"}
	page, err := reads.AdvancedLoader(ctx, p.ID, "SSB", o.Name, opt)
	if err != nil || page.Editable == nil || *page.Editable || !page.HasMore || len(page.Rows) != 1 || page.Rows[0][1].Text != label {
		t.Fatal("first page", err)
	}
	opt.Offset = 1
	page, err = reads.AdvancedLoader(ctx, p.ID, "SSB", o.Name, opt)
	if err != nil || len(page.Rows) != 1 || page.Rows[0][0].Text != "2" {
		t.Fatal("offset", err)
	}
	opt.Offset, opt.FilterColumn, opt.FilterMode, opt.FilterValue = 0, "C_NAME", "equal", label
	page, err = reads.AdvancedLoader(ctx, p.ID, "SSB", o.Name, opt)
	if err != nil || len(page.Rows) != 1 || page.HasMore || page.Rows[0][0].Text != "1" {
		t.Fatal("filter", err)
	}
	if count, err := reads.Count(ctx, p.ID, "SSB", o.Name); err != nil || count != 300 {
		t.Fatal("count", count, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Execute(ctx, "SSB", "SELECT 1"); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("lease survived close", err)
	}
	if _, err = s.Namespaces(ctx); !errors.Is(err, contract.ErrRevoked) {
		t.Fatal("catalog survived close", err)
	}
	bad := p
	bad.Database = "nyadb_absent_project"
	if other, err := provider.Open(ctx, bad, password); err == nil {
		other.Close()
		t.Fatal("opened a missing project")
	}
	invalid := "invalid-fixture-credential"
	if other, err := provider.Open(ctx, p, invalid); err == nil {
		other.Close()
		t.Fatal("invalid login succeeded")
	} else if strings.Contains(err.Error(), invalid) {
		t.Fatal("login error exposed credentials")
	}
}
