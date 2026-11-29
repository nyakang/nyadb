package firebird

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestFirebirdNativeStreamingExportValuesLimitsAndSnapshot(t *testing.T) {
	f, store, c := fixture(t)
	ctx := context.Background()
	s, e := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10301, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	var rows [][]contract.DataValue
	e = s.export(ctx, s.profileID, c.Database, "EXPORT103", contract.DataOptions{}, nil, func(v []contract.DataValue) error { rows = append(rows, v); return nil })
	if e != nil || len(rows) != 3 {
		t.Fatal("full native export", e, len(rows))
	}
	want := make([]byte, 1<<20)
	for i := range want {
		want[i] = byte(i)
	}
	if !bytes.Equal(rows[0][1].Bytes, want) || rows[0][2].Text != strings.Repeat("\x00猫😀'--", 8192) || rows[0][3].Text != "123456789012345678901234567890.12345678" || rows[0][5].Text != "12:34:56.7891 Asia/Shanghai" || rows[1][1].Null || len(rows[1][1].Bytes) != 0 || rows[1][2].Null || rows[1][2].Text != "" || !rows[2][1].Null || !rows[2][2].Null {
		t.Fatal("complete binary/UTF8/decimal/temporal values")
	}
	for i, row := range rows {
		for j, v := range row {
			if j == 0 || v.Null {
				continue
			}
			data := []byte(v.Text)
			if v.Binary {
				data = v.Bytes
			}
			if e = os.WriteFile(filepath.Join(f.Directory, fmt.Sprintf("export103-%d-%d.bin", i+1, j+1)), data, 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	var projected [][]contract.DataValue
	e = s.export(ctx, s.profileID, c.Database, "EXPORT103", contract.DataOptions{FilterColumn: "ID", FilterMode: "less", FilterValue: "3", SortColumn: "ID", SortDescending: true}, []string{"TXT", "ID"}, func(v []contract.DataValue) error { projected = append(projected, v); return nil })
	if e != nil || len(projected) != 2 || projected[0][1].Text != "2" || projected[1][0].Text != rows[0][2].Text {
		t.Fatal("projection filter order", e)
	}
	count := 0
	e = s.export(ctx, s.profileID, c.Database, "EXPORT_VIEW103", contract.DataOptions{Object: s.Namespace("").Object("view", "EXPORT_VIEW103")}, []string{"TXT", "RAW"}, func(v []contract.DataValue) error { count++; return nil })
	if e != nil || count != 3 {
		t.Fatal("unkeyed view export", e, count)
	}
	for _, fields := range [][]string{{"ID", "ID"}, {"foreign"}} {
		if e = s.export(ctx, s.profileID, c.Database, "EXPORT103", contract.DataOptions{}, fields, func([]contract.DataValue) error { t.Fatal("invalid projection reached sink"); return nil }); e == nil {
			t.Fatal("invalid projection accepted")
		}
	}
	var columns []string
	for i := range 16 {
		columns = append(columns, "B"+strconv.Itoa(i))
	}
	exact := contract.DataOptions{FilterColumn: "ID", FilterMode: "equal", FilterValue: "1"}
	e = s.export(ctx, s.profileID, c.Database, "EXPORT_LIMIT103", exact, columns, func(v []contract.DataValue) error {
		if len(v) != 16 {
			t.Fatal("row projection")
		}
		for _, cell := range v {
			if !bytes.Equal(cell.Bytes, want) {
				t.Fatal("16MiB row corrupt")
			}
		}
		return nil
	})
	if e != nil {
		t.Fatal("exact 16MiB export", e)
	}
	for _, test := range []struct {
		fields []string
		id     string
	}{{append(append([]string{}, columns...), "EXTRA"), "1"}, {[]string{"B0"}, "2"}} {
		exact.FilterValue = test.id
		e = s.export(ctx, s.profileID, c.Database, "EXPORT_LIMIT103", exact, test.fields, func([]contract.DataValue) error { t.Fatal("oversize row emitted"); return nil })
		var failure *contract.DataExportError
		if !errors.Is(e, contract.ErrDataEditLimit) || !errors.As(e, &failure) || failure.Reason != "incomplete" {
			t.Fatal("export byte limit", e)
		}
	}
	q, e := s.ReserveQuery(10301)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	count = 0
	e = s.export(ctx, s.profileID, c.Database, "EXPORT_SNAPSHOT103", contract.DataOptions{}, nil, func(v []contract.DataValue) error {
		count++
		if v[1].Text != "original" {
			t.Fatal("mixed snapshots", count, v[1].Text)
		}
		if count == 1 {
			_, e := q.Execute(ctx, c.Database, "UPDATE EXPORT_SNAPSHOT103 SET VALUE_TEXT='changed' WHERE ID=4")
			return e
		}
		return nil
	})
	if e != nil || count != 4 {
		t.Fatal("repeatable-read cursor", e, count)
	}
	var encoded bytes.Buffer
	if e = s.jsonl(ctx, s.Namespace("").Object("table", "EXPORT103"), &encoded); e != nil {
		t.Fatal(e)
	}
	decoder := json.NewDecoder(&encoded)
	for _, want := range rows {
		var got []contract.DataValue
		if e = decoder.Decode(&got); e != nil || !reflect.DeepEqual(got, want) {
			t.Fatal("JSONL complete types", e)
		}
	}
	sentinel := errors.New("destination failed")
	e = s.export(ctx, s.profileID, c.Database, "EXPORT103", contract.DataOptions{}, []string{"ID"}, func([]contract.DataValue) error { return sentinel })
	var failure *contract.DataExportError
	if !errors.Is(e, sentinel) || !errors.As(e, &failure) || failure.Reason != "sink_failed" {
		t.Fatal("sink failure lost", e)
	}
	var receipt exportReceipt
	if json.Unmarshal([]byte(failure.NativeJSON), &receipt) != nil || receipt.Closed == nil || !receipt.Closed.Receipt.ExecutorAcknowledged || receipt.LastPage == nil || len(receipt.LastPage.Original) == 0 || receipt.RowsEmitted != 0 {
		t.Fatal("original export receipt")
	}
	f.evidence(t, "export103.json", map[string]any{"full_values_independent_files": true, "exact_field_bytes": 1 << 20, "exact_row_bytes": 16 << 20, "one_byte_over_rejected": true, "repeatable_snapshot_concurrent_commit": true, "unkeyed_view": true, "sink_receipt": receipt})
}

func TestFirebirdNativeExportCancellationAcknowledgesOriginalExecutor(t *testing.T) {
	f, store, c := fixture(t)
	ctx := context.Background()
	s, e := (Provider{Store: store, Started: f.started}).OpenManaged(ctx, 10302, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	q, e := s.ReserveQuery(10302)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	for _, sql := range []string{`CREATE FUNCTION "SlowExport103" RETURNS BIGINT AS DECLARE VARIABLE I BIGINT; BEGIN I=0; WHILE(I<1000000000) DO I=I+1; RETURN I; END`, `CREATE VIEW "SlowExportView103" AS SELECT "SlowExport103"() AS "id" FROM RDB$DATABASE`} {
		if _, e = q.Execute(ctx, c.Database, sql); e != nil {
			t.Fatal(e)
		}
	}
	child, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- s.export(child, s.profileID, c.Database, "SlowExportView103", contract.DataOptions{}, nil, func([]contract.DataValue) error { return errors.New("slow cancelled row emitted") })
	}()
	observed := false
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		r, e := q.Execute(ctx, c.Database, `SELECT COUNT(*) FROM MON$STATEMENTS WHERE MON$STATE=1 AND MON$ATTACHMENT_ID<>CURRENT_CONNECTION AND MON$SQL_TEXT CONTAINING 'FROM "SlowExportView103"'`)
		if e != nil {
			t.Fatal(e)
		}
		if r.Sets[0].Rows[0][0].Text != "0" {
			observed = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !observed {
		t.Fatal("original native executor not observed")
	}
	cancel()
	select {
	case e = <-done:
	case <-time.After(25 * time.Second):
		t.Fatal("original exporter not settled")
	}
	var failure *contract.DataExportError
	if !errors.Is(e, context.Canceled) || !errors.As(e, &failure) || failure.Reason != "cancelled" {
		t.Fatal("cancel receipt", e)
	}
	var receipt exportReceipt
	if json.Unmarshal([]byte(failure.NativeJSON), &receipt) != nil || receipt.LastPage == nil || (!receipt.LastPage.Receipt.ExecutorAcknowledged && !receipt.LastPage.Receipt.ProcessExitConfirmed) || receipt.Closed == nil {
		t.Fatal("original executor acknowledgement missing")
	}
	if e = s.export(ctx, s.profileID, c.Database, "EXPORT103", contract.DataOptions{}, []string{"ID"}, func([]contract.DataValue) error { return nil }); e != nil {
		t.Fatal("explicit fresh export after cancellation", e)
	}
	f.evidence(t, "export-cancel103.json", receipt)
}
