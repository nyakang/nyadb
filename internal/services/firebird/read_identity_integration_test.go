package firebird

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestFirebirdNativeUnkeyedOriginalIdentityExports(t *testing.T) {
	f, store, c := fixture(t)
	ctx := context.Background()
	s, e := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10501, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	page := func(table string) *contract.DataPage {
		t.Helper()
		p, e := s.dataPage(ctx, s.profileID, c.Database, table, contract.DataOptions{Limit: 20})
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	p := page("UNKEYED105")
	if len(p.Rows) != 5 || p.Editable == nil || *p.Editable || p.StableOrder {
		t.Fatal("unkeyed capability changed")
	}
	for i, snapshot := range p.RowSnapshots {
		if snapshot == nil || snapshot.ReadToken == "" || p.RowRefs[i] != nil || len(snapshot.Ref.Columns) != 0 {
			t.Fatal("read token missing or became edit key", i)
		}
	}
	if p.RowSnapshots[0].ReadToken == p.RowSnapshots[1].ReadToken {
		t.Fatal("duplicate row identities collapsed")
	}
	object := s.Namespace("").Object("table", "UNKEYED105")
	request := contract.DataExportRequest{Object: object, Rows: []*contract.RowSnapshot{p.RowSnapshots[2], p.RowSnapshots[0], p.RowSnapshots[1], p.RowSnapshots[3], p.RowSnapshots[4]}}
	var rows [][]contract.DataValue
	e = s.exportStream(ctx, request, func(r contract.DataExportRecord) error { rows = append(rows, r.Values); return nil })
	want := make([]byte, 1<<20)
	for i := range want {
		want[i] = byte(i)
	}
	if e != nil || len(rows) != 5 || rows[0][0].Text != "third" || !bytes.Equal(rows[1][1].Bytes, want) || rows[1][2].Text != strings.Repeat("猫😀\x00'--", 8192) || !bytes.Equal(rows[1][1].Bytes, rows[2][1].Bytes) || rows[3][1].Null || len(rows[3][1].Bytes) != 0 || !rows[4][1].Null {
		t.Fatal("unkeyed complete export", e)
	}
	for i, row := range rows {
		for j, v := range row {
			if v.Null {
				continue
			}
			data := []byte(v.Text)
			if v.Binary {
				data = v.Bytes
			}
			if e = os.WriteFile(f.Directory+"/unkeyed105-"+string(rune('0'+i))+"-"+string(rune('0'+j))+".bin", data, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	expectChanged := func(r contract.DataExportRequest) {
		t.Helper()
		count := 0
		e := s.exportStream(ctx, r, func(contract.DataExportRecord) error { count++; return nil })
		var receipt *contract.DataExportError
		if !errors.As(e, &receipt) || receipt.Reason != "source_changed" || count != 0 {
			t.Fatal("invalid original row accepted", e, count)
		}
	}
	for _, mutate := range []func(*contract.RowSnapshot){func(r *contract.RowSnapshot) { r.ReadToken = p.RowSnapshots[1].ReadToken + "0" }, func(r *contract.RowSnapshot) { r.Metadata += "foreign" }, func(r *contract.RowSnapshot) { *r.Fingerprints[1] = strings.Repeat("0", 64) }, func(r *contract.RowSnapshot) { r.Ref.Object.Name = "foreign" }, func(r *contract.RowSnapshot) { r.Ref.Columns = []string{"LABEL"} }} {
		r := request.Clone()
		r.Rows = r.Rows[1:2]
		mutate(r.Rows[0])
		expectChanged(r)
	}
	tmeta, e := s.dataMetadata(ctx, s.profileID, c.Database, "UNKEYED105")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.originalWhere(tmeta, p.RowSnapshots[0]); !errors.Is(e, contract.ErrDataReadOnly) {
		t.Fatal("read token enabled mutation", e)
	}
	if _, e = s.readDataRow(ctx, s.profileID, c.Database, "UNKEYED105", p.RowSnapshots[0].Ref); e == nil {
		t.Fatal("read token enabled edit completion")
	}
	if _, e = s.dataChunk(ctx, s.profileID, c.Database, "UNKEYED105", "RAW", p.RowSnapshots[0].Ref, 0, 1024); e == nil {
		t.Fatal("read token enabled unqualified chunk")
	}
	for _, kind := range []string{"update", "delete"} {
		edit := contract.DataEdit{Kind: kind, Original: p.RowSnapshots[0]}
		if kind == "update" {
			edit.Values = map[string]contract.DataValue{"LABEL": {Kind: contract.Text, Text: "forbidden"}}
		}
		result, e := s.save(ctx, s.profileID, c.Database, "UNKEYED105", []contract.DataEdit{edit})
		if !errors.Is(e, contract.ErrDataReadOnly) || result.CommitConfirmed || result.CommitUncertain || result.Applied != 0 {
			t.Fatal("read token enabled real mutation", kind, e)
		}
	}
	domain := page("DOMAIN_KEY105")
	if !domain.StableOrder || domain.RowRefs[0] == nil || domain.RowSnapshots[0].ReadToken != "" || domain.Editable == nil || !*domain.Editable {
		t.Fatal("domain display words disabled real key")
	}
	domainWrite, e := s.save(ctx, s.profileID, c.Database, "DOMAIN_KEY105", []contract.DataEdit{{Kind: "update", Original: domain.RowSnapshots[0], Values: map[string]contract.DataValue{"TXT": {Kind: contract.Text, Text: "verified domain key"}}}})
	if e != nil || !domainWrite.CommitConfirmed || domainWrite.Applied != 1 {
		t.Fatal("real domain key write", e)
	}
	view, e := s.dataPage(ctx, s.profileID, c.Database, "UNKEYED_VIEW105", contract.DataOptions{Limit: 20})
	if e != nil || view.RowRefs[0] != nil || view.RowSnapshots[0] != nil {
		t.Fatal("view identity fabricated", e)
	}
	q, e := s.ReserveQuery(10501)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	execute := func(sql string) {
		t.Helper()
		if _, e = q.Execute(ctx, c.Database, sql); e != nil {
			t.Fatal(e)
		}
	}
	// Pseudo-column tokens must not resolve user fields with the same names.
	execute(`CREATE TABLE SHADOW105("RDB$DB_KEY" VARBINARY(8),"RDB$RECORD_VERSION" BIGINT)`)
	execute(`INSERT INTO SHADOW105 VALUES(X'0102030405060708',999)`)
	shadow := page("SHADOW105")
	if shadow.RowSnapshots[0] == nil || strings.Split(shadow.RowSnapshots[0].ReadToken, ":")[1] == "0102030405060708" {
		t.Fatal("physical identity shadowed by user column")
	}
	count := 0
	e = s.exportStream(ctx, contract.DataExportRequest{Object: s.Namespace("").Object("table", "SHADOW105"), Rows: shadow.RowSnapshots}, func(r contract.DataExportRecord) error {
		count++
		if !bytes.Equal(r.Values[0].Bytes, []byte{1, 2, 3, 4, 5, 6, 7, 8}) || r.Values[1].Text != "999" {
			t.Fatal("shadow columns corrupted")
		}
		return nil
	})
	if e != nil || count != 1 {
		t.Fatal("shadow column original export", e, count)
	}
	// Each subsequent selection query must see the first query's read snapshot.
	request.Rows = []*contract.RowSnapshot{p.RowSnapshots[0], p.RowSnapshots[2]}
	request = request.Clone()
	emitted := 0
	e = s.exportStream(ctx, request, func(r contract.DataExportRecord) error {
		emitted++
		if r.Values[2].Text != strings.Repeat("猫😀\x00'--", 8192) {
			t.Fatal("mixed native snapshots")
		}
		if emitted == 1 {
			execute("UPDATE UNKEYED105 SET TXT='changed suffix' WHERE LABEL='third'")
			request.Rows[1].ReadToken = "changed caller"
		}
		return nil
	})
	if e != nil || emitted != 2 {
		t.Fatal("selected original native snapshot", e, emitted)
	}
	request.Rows = []*contract.RowSnapshot{p.RowSnapshots[2]}
	expectChanged(request)
	// Delete the first duplicate; the identical remaining row must never repair it.
	original := p.RowSnapshots[0]
	key := strings.Split(original.ReadToken, ":")[1]
	execute("DELETE FROM UNKEYED105 WHERE RDB$DB_KEY=X'" + key + "'")
	request.Rows = []*contract.RowSnapshot{original}
	expectChanged(request)
	execute("INSERT INTO UNKEYED105 SELECT LABEL,RAW,TXT FROM UNKEYED105 WHERE LABEL='duplicate' ROWS 1")
	expectChanged(request)
	// Same bytes restored after a committed update are a new record version.
	p = page("UNKEYED105")
	var third *contract.RowSnapshot
	for i, row := range p.Rows {
		if row[0].Text == "third" {
			third = p.RowSnapshots[i]
		}
	}
	execute("UPDATE UNKEYED105 SET TXT='temporary' WHERE LABEL='third'")
	execute("UPDATE UNKEYED105 SET TXT='changed suffix' WHERE LABEL='third'")
	request.Rows = []*contract.RowSnapshot{third}
	expectChanged(request)
	// Identical DDL+values cannot adopt a different relation incarnation.
	execute("CREATE TABLE RECREATE105(TXT VARCHAR(20))")
	execute("INSERT INTO RECREATE105 VALUES('original')")
	saved := page("RECREATE105").RowSnapshots
	execute("DROP TABLE RECREATE105")
	execute("CREATE TABLE RECREATE105(TXT VARCHAR(20))")
	execute("INSERT INTO RECREATE105 VALUES('original')")
	expectChanged(contract.DataExportRequest{Object: s.Namespace("").Object("table", "RECREATE105"), Rows: saved})
	fresh, e := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10501, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer fresh.Close()
	e = fresh.exportStream(ctx, contract.DataExportRequest{Object: object, Rows: []*contract.RowSnapshot{p.RowSnapshots[0]}}, func(contract.DataExportRecord) error { t.Fatal("token adopted new session"); return nil })
	if e == nil {
		t.Fatal("old token adopted")
	}
	raw, _ := json.Marshal(map[string]any{"complete_duplicates_original_order": true, "read_token_not_edit_key": true, "same_snapshot_concurrent_commit": true, "changed_deleted_reinserted_reverted_recreated_rejected": true, "foreign_session_rejected": true, "native_column_generation_key": true})
	if e = os.WriteFile(f.Directory+"/read-identity105.json", raw, 0600); e != nil {
		t.Fatal(e)
	}
}
