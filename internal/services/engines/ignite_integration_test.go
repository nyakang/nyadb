package engines

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"testing"
	"time"

	ignite "github.com/amsokol/ignite-go-client/binary/v1"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestIgniteV2RealSQLMetadataAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_IGNITE_IT") != "1" {
		t.Skip("requires explicit disposable Apache Ignite 2 broker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := ignite.Connect(ignite.ConnInfo{Network: "tcp", Host: "127.0.0.1", Port: 10800, Major: 1, Minor: 1, Patch: 0, Dialer: net.Dialer{Timeout: 10 * time.Second}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.CacheCreateWithName("PUBLIC"); err != nil {
		t.Logf("cache already exists: %v", err)
	}
	p, _ := connections.Defaults(connections.Ignite)
	p.ID, p.Name, p.Host, p.Port = 11001, "Ignite integration", "127.0.0.1", 10800
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	q, err := raw.(contract.QueryProvider).ReserveQuery(11001)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	table := fmt.Sprintf("NYA2%d", time.Now().UnixNano())
	if _, err = q.Execute(ctx, "PUBLIC", "CREATE TABLE "+table+" (ID INT PRIMARY KEY, NAME VARCHAR)"); err != nil {
		t.Fatal(err)
	}
	defer dropIgniteTable(t, p, table)
	if _, err = q.Execute(ctx, "PUBLIC", "INSERT INTO "+table+" (ID, NAME) VALUES (1, 'ignite')"); err != nil {
		t.Fatal(err)
	}
	result, err := q.Execute(ctx, "PUBLIC", "SELECT ID, NAME FROM "+table)
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][1].Text != "ignite" {
		t.Fatalf("query result=%+v err=%v", result, err)
	}
	meta := raw.(contract.MetadataProvider)
	namespaces, err := meta.Namespaces(ctx)
	if err != nil || len(namespaces) != 1 || namespaces[0].Ref.Schema != "PUBLIC" {
		t.Fatalf("Ignite namespaces=%+v err=%v", namespaces, err)
	}
	objects, err := meta.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "PUBLIC"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, object := range objects {
		if object.Ref.Name == table && object.Ref.Kind == "table" {
			found = true
		}
	}
	if !found {
		check, checkErr := q.Execute(ctx, "PUBLIC", "SELECT TABLE_NAME, TABLE_TYPE FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA='PUBLIC' AND TABLE_NAME='"+table+"'")
		t.Fatalf("Ignite table missing from metadata: %+v direct=%+v directErr=%v", objects, check, checkErr)
	}
	if _, err = meta.TableMetadata(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "PUBLIC"}.Object("table", table)); err != nil {
		t.Fatal(err)
	}
	verifyIgniteGrid(t, ctx, raw.(*Session), q, table)
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("explicit recovery failed: ", err)
	}
	defer recovered.Close()
}

func TestIgniteV3RealSQLMetadataEditingAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_IGNITE3_IT") != "1" {
		t.Skip("requires explicit disposable Apache Ignite 3 broker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	p, _ := connections.Defaults(connections.Ignite3)
	p.ID, p.Name, p.Host, p.Port = 11003, "Ignite 3 integration", "127.0.0.1", 10800
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	q, err := raw.(contract.QueryProvider).ReserveQuery(uint64(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	table := fmt.Sprintf("NYA3%d", time.Now().UnixNano())
	defer q.Release()
	if _, err = q.Execute(ctx, "PUBLIC", "CREATE TABLE "+table+" (ID INT PRIMARY KEY, NAME VARCHAR)"); err != nil {
		t.Fatal(err)
	}
	defer dropIgniteTable(t, p, table)
	if _, err = q.Execute(ctx, "PUBLIC", "INSERT INTO "+table+" (ID, NAME) VALUES (1, 'ignite3')"); err != nil {
		t.Fatal(err)
	}
	result, err := q.Execute(ctx, "PUBLIC", "SELECT ID, NAME FROM "+table)
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][1].Text != "ignite3" {
		t.Fatalf("query result=%+v err=%v", result, err)
	}
	meta := raw.(contract.MetadataProvider)
	namespaces, err := meta.Namespaces(ctx)
	if err != nil || len(namespaces) == 0 {
		t.Fatalf("Ignite3 namespaces=%+v err=%v", namespaces, err)
	}
	objects, err := meta.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "PUBLIC"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, object := range objects {
		if object.Ref.Name == table && object.Ref.Kind == "table" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Ignite3 table missing from metadata: %+v", objects)
	}
	if _, err = meta.TableMetadata(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database, Schema: "PUBLIC"}.Object("table", table)); err != nil {
		t.Fatal(err)
	}
	verifyIgniteGrid(t, ctx, raw.(*Session), q, table)
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal("explicit recovery failed: ", err)
	}
	defer recovered.Close()
}

func dropIgniteTable(t *testing.T, p connections.Profile, table string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	session, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Error(err)
		return
	}
	defer session.Close()
	q, err := session.(contract.QueryProvider).ReserveQuery(89)
	if err != nil {
		t.Error(err)
		return
	}
	defer q.Release()
	if _, err = q.Execute(ctx, "PUBLIC", "DROP TABLE "+table); err != nil {
		t.Error(err)
	}
}

func verifyIgniteGrid(t *testing.T, ctx context.Context, s *Session, q contract.QueryLease, table string) {
	t.Helper()
	runtime := contract.ComposeData(s)
	o := s.Namespace("PUBLIC").Object("table", table)
	load := func(offset int64) *contract.DataPage {
		t.Helper()
		page, err := runtime.AdvancedLoader(ctx, s.id, "PUBLIC", table, contract.DataOptions{Object: o, Limit: 1, Offset: offset})
		if err != nil {
			t.Fatal("grid", err)
		}
		if !page.LiveRead || !page.StableOrder || page.PagingMode != "offset" || page.KeysetAvailable || len(page.Rows) != 1 || page.Editable == nil || !*page.Editable || page.RowSnapshots[0] == nil || !slices.Equal(page.RowRefs[0].Columns, []string{"ID"}) || page.Rows[0][0].Value.Kind != contract.Integer {
			t.Fatalf("invalid key or typed page: %+v", page)
		}
		return page
	}
	save := func(edits ...contract.DataEdit) (*contract.DataEditResult, error) {
		return runtime.Saver(ctx, s.id, "PUBLIC", table, edits)
	}
	accepted := func(edit contract.DataEdit) {
		t.Helper()
		r, err := save(edit)
		if err != nil || !contract.DataWriteComplete(r, 1) || r.Applied != 1 || !r.RefreshRequired {
			t.Fatal(edit.Kind, r, err)
		}
	}
	page := load(0)
	if page.RowRefs[0].Object != o {
		t.Fatal("foreign object")
	}
	row, err := runtime.RowReader(ctx, s.id, "PUBLIC", table, *page.RowRefs[0])
	if err != nil || row.Snapshot == nil || row.Values["NAME"].Text != page.Rows[0][1].Value.Text {
		t.Fatal("complete row", err)
	}
	if runtime.Transactions.Begin != nil || runtime.Chunk != nil {
		t.Fatal("unsupported actions exposed")
	}
	count, err := runtime.Count(ctx, s.id, "PUBLIC", table)
	if err != nil || count != 1 {
		t.Fatal("count", count, err)
	}
	edit := contract.DataEdit{Kind: "update", Original: page.RowSnapshots[0], Values: map[string]contract.DataValue{"NAME": {Kind: contract.Text, Text: "edited"}}}
	if _, err := save(edit, edit); !errors.Is(err, contract.ErrUnsupported) {
		t.Fatal("batch", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if r, err := runtime.Saver(canceled, s.id, "PUBLIC", table, []contract.DataEdit{edit}); err == nil || r != nil {
		t.Fatal("pre-canceled write", err)
	}
	accepted(edit)
	if got := load(0).Rows[0][1].Value.Text; got != "edited" {
		t.Fatal("write missing", got)
	}
	if _, err := save(edit); !errors.Is(err, ErrConflict) {
		t.Fatal("stale write", err)
	}
	accepted(contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"ID": {Kind: contract.Integer, Text: "-300000"}, "NAME": {Null: true}}})
	first := load(0)
	if !first.HasMore || first.Rows[0][0].Value.Text != "-300000" || first.Rows[0][1].Value.Kind != contract.Null || load(1).Rows[0][0].Value.Text != "1" {
		t.Fatal("signed, NULL or pagination lost")
	}
	accepted(contract.DataEdit{Kind: "update", Original: first.RowSnapshots[0], Values: map[string]contract.DataValue{"NAME": {Kind: contract.Text, Text: ""}}})
	first = load(0)
	if v := first.Rows[0][1].Value; v.Kind != contract.Text || v.Text != "" {
		t.Fatal("empty string changed", v)
	}
	accepted(contract.DataEdit{Kind: "delete", Original: first.RowSnapshots[0]})
	r, err := q.Execute(ctx, "PUBLIC", "SELECT ID, NAME FROM "+table)
	if err != nil || len(r.Sets[0].Rows) != 1 || r.Sets[0].Rows[0][1].Text != "edited" {
		t.Fatal("readback", err)
	}
	if s.kind == connections.Ignite3 {
		r, err = q.Execute(ctx, "PUBLIC", "SELECT DATE '2024-02-29', TIME '12:34:56', TIMESTAMP '2024-02-29 11:24:35.456', CAST('12345678-abcd-1234-9999-abcdeabcdef0' AS UUID), X'80FF', TRUE")
		if err != nil {
			t.Fatal(err)
		}
		native := r.Sets[0].Rows[0]
		if native[0].Text != "2024-02-29" || native[1].Text != "12:34:56" || native[2].Text != "2024-02-29 11:24:35.456" || native[3].Text != "12345678-abcd-1234-9999-abcdeabcdef0" || !slices.Equal(native[4].Bytes, []byte{128, 255}) || native[5].Text != "true" {
			t.Fatal("native fields", native)
		}
		r, err = q.Execute(ctx, "PUBLIC", "SELECT X, -1, CAST(NULL AS VARCHAR), '', CAST(-1.23 AS DECIMAL(8,2)) FROM TABLE(SYSTEM_RANGE(1,540)) ORDER BY X")
		if err != nil || len(r.Sets[0].Rows) != 540 {
			t.Fatal("cursor", err)
		}
		last := r.Sets[0].Rows[539]
		if last[0].Text != "540" || last[1].Text != "-1" || last[2].Kind != contract.Null || last[3].Kind != contract.Text || last[3].Text != "" || last[4].Text != "-1.23" {
			t.Fatal("tuple", last)
		}
	}
}
