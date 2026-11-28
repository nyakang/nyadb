package dbruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
)

// Both native modes use the real builtin publication boundary. The static
// plain fixture is produced by the server's own indexer, never by SQL mocks.
func TestManticoreNativePublicModePagesFieldsEditsAndMetadata(t *testing.T) {
	f := manticorefixture.Read(t)
	plain := os.Getenv("NYADB_MANTICORE_PLAIN_IT") == "1"
	ctx := context.Background()
	m := New()
	RegisterBuiltins(m, nil)
	defer m.Close()
	p := f.Profile(t, 9401)
	warm, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil || s.Generation() <= warm.Generation() {
		t.Fatal("public generation", err)
	}
	q, err := s.(contract.QueryProvider).ReserveQuery(9401)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		out, e := q.Execute(ctx, "Manticore", sql)
		if e != nil {
			t.Fatal(sql, e)
		}
		return out
	}
	table, kind, field := "nyadb_plain", "local", "title"
	long := " " + strings.Repeat("猫", 2049)
	columns, editKinds := []string{"id", "title", "qty"}, []string{"update"}
	if !plain {
		table, kind, field = fmt.Sprintf("nyadb_public_modes94_%d", time.Now().UnixNano()), "percolate", "tags"
		long = " " + strings.Repeat("猫🙂", 1025)
		columns, editKinds = []string{"id", "query", "tags", "filters"}, []string{"insert", "delete", "replace"}
		run("CREATE TABLE " + table + " (title text, tag string) type='pq'")
		defer run("DROP TABLE " + table)
		for start := 1; start <= 2008; start += 250 {
			var values []string
			for id := start; id < start+250 && id <= 2008; id++ {
				tags := fmt.Sprintf("group%d", id%3)
				if id == 1 {
					tags = long
				}
				values = append(values, fmt.Sprintf("(%d,'hello','%s','')", id, tags))
			}
			run("INSERT INTO " + table + " (id,query,tags,filters) VALUES " + strings.Join(values, ","))
		}
	}
	ns := m.Namespace(p.ID, "Manticore")
	object := ns.Object("table", table)
	meta := s.(contract.MetadataProvider)
	objects, err := meta.Browse(ctx, ns)
	if err != nil || !slices.ContainsFunc(objects, func(o contract.DBObject) bool { return o.Ref == object && o.Engine == kind }) {
		t.Fatal("native mode not present in public metadata", err)
	}
	structure, err := meta.TableMetadata(ctx, object)
	if err != nil || structure.Engine != kind || len(structure.Columns) != len(columns) {
		t.Fatal("public mode metadata", structure, err)
	}
	for i, c := range structure.Columns {
		if c.Name != columns[i] {
			t.Fatal("stored-row schema replaced by match-input fields", structure.Columns)
		}
	}
	if plain {
		var observation contract.NativeMetadataObservation
		if structure.Definition != "" || len(structure.Definitions) != 2 || json.Unmarshal([]byte(structure.Definitions[0].SQL), &observation) != nil || observation.ErrorCode != 1146 || observation.SQLState != "42S02" || observation.Error != "table 'nyadb_plain' is not real-time or percolate" {
			t.Fatal("native plain DDL error must not become an absent table", structure)
		}
	} else if !strings.Contains(structure.Definition, "title text") || !strings.Contains(structure.Definition, "tag string") {
		t.Fatal("original percolate match-input definition missing", structure.Definition)
	}
	doc, err := contract.ComposeData(s).ReserveDocument(object)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	r := doc.Runtime()
	page, err := r.AdvancedLoader(ctx, p.ID, ns.Catalog, table, contract.DataOptions{Object: object, Limit: 7})
	if err != nil || page.Object != object || !slices.Equal(page.Columns, columns) || !slices.Equal(page.EditKinds, editKinds) || len(page.Rows) != 7 || !page.HasMore || page.RowRefs[0].Object != object || page.Rows[0][0].Value.Kind != contract.Integer {
		t.Fatal("public original mode page/permissions", page, err)
	}
	fieldIndex := slices.Index(columns, field)
	if !page.Rows[0][fieldIndex].Truncated || len([]rune(page.Rows[0][fieldIndex].Text)) != 1024 {
		t.Fatal("bounded original field preview")
	}
	var complete string
	for offset := int64(0); offset < int64(len([]rune(long))); offset += 1024 {
		chunk, e := r.Chunk(ctx, p.ID, ns.Catalog, table, field, *page.RowRefs[0], offset, 1024)
		if e != nil || chunk.TotalUnits != int64(len([]rune(long))) || len([]rune(chunk.Text)) > 1024 {
			t.Fatal("original bounded field", chunk, e)
		}
		complete += chunk.Text
	}
	if complete != long {
		t.Fatal("complete original field changed")
	}
	full, err := r.RowReader(ctx, p.ID, ns.Catalog, table, *page.RowRefs[0])
	if err != nil || full.Values[field].Text != long || full.Snapshot.Ref.Object != object {
		t.Fatal("full original row", err)
	}
	if n, e := r.Count(ctx, p.ID, ns.Catalog, table); e != nil || n != 2008 {
		t.Fatal("mode count", n, e)
	}
	info, err := r.TableInfo(ctx, p.ID, ns.Catalog, table)
	if err != nil || info.Engine != kind || info.EstimatedRows == nil || *info.EstimatedRows != 2008 {
		t.Fatal("native mode info", info, err)
	}
	exported := 0
	err = r.Exporter(ctx, p.ID, ns.Catalog, table, contract.DataOptions{Object: object}, columns, func(row []contract.DataValue) error {
		exported++
		if len(row) != len(columns) || row[0].Text != fmt.Sprint(exported) || exported == 1 && row[fieldIndex].Text != long {
			return errors.New("original complete export changed")
		}
		return nil
	})
	if err != nil || exported != 2008 {
		t.Fatal("complete mode export", exported, err)
	}
	beyond, err := r.Loader(ctx, p.ID, ns.Catalog, table, 1000, 7)
	if err != nil || len(beyond.Rows) != 7 || beyond.Rows[0][0].Text != "1001" || beyond.Rows[6][0].Text != "1007" {
		t.Fatal("public page beyond default match limit", beyond, err)
	}
	filter, a, b, last := "qty", "1", "2", "32"
	if !plain {
		filter, a, b, last = "tags", "group1", "group2", "20"
	}
	ra, rb := contract.DataFilterRule{Column: filter, Mode: "equal", Value: a}, contract.DataFilterRule{Column: filter, Mode: "equal", Value: b}
	filtered, err := r.AdvancedLoader(ctx, p.ID, ns.Catalog, table, contract.DataOptions{Object: object, Limit: 7, Condition: &contract.FilterExpression[contract.DataFilterRule]{Op: "or", Children: []contract.FilterExpression[contract.DataFilterRule]{{Op: "rule", Rule: &ra}, {Op: "rule", Rule: &rb}}}, Sorts: []contract.DataSortRule{{Column: filter, Descending: true}, {Column: "id"}}})
	if err != nil || len(filtered.Rows) != 7 || filtered.Rows[0][0].Text != "2" || filtered.Rows[6][0].Text != last {
		t.Fatal("native mode filter/sort", filtered, err)
	}
	page, err = r.Loader(ctx, p.ID, ns.Catalog, table, 0, 7)
	if err != nil {
		t.Fatal(err)
	}
	full, err = r.RowReader(ctx, p.ID, ns.Catalog, table, *page.RowRefs[0])
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(edits ...contract.DataEdit) *contract.DataEditResult {
		t.Helper()
		plan, e := r.PreviewEdits(ctx, p.ID, ns.Catalog, table, edits)
		if e != nil {
			t.Fatal("public mode preview", e)
		}
		defer plan.Close()
		out, e := r.SubmitEdits(ctx, p.ID, ns.Catalog, table, plan)
		if e != nil || !contract.DataWriteComplete(out, len(edits)) || out.CommitConfirmed || out.Sequential.Object != object {
			t.Fatal("original native write receipt", out, e)
		}
		if _, e = r.SubmitEdits(ctx, p.ID, ns.Catalog, table, plan); e == nil {
			t.Fatal("original consumed plan replayed")
		}
		return out
	}
	receipts := map[string]any{}
	if plain {
		for _, edit := range []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"qty": {Text: "3"}}}, {Kind: "delete", Original: full.Snapshot}, {Kind: "update", Original: full.Snapshot, Values: map[string]contract.DataValue{"title": {Text: "forbidden"}}}} {
			if _, e := r.PreviewEdits(ctx, p.ID, ns.Catalog, table, []contract.DataEdit{edit}); !errors.Is(e, contract.ErrUnsupported) {
				t.Fatal("unsupported plain edit admitted", e)
			}
		}
		defer run("UPDATE nyadb_plain SET qty=1 WHERE id=1")
		receipts["update"] = mutate(contract.DataEdit{Kind: "update", Original: full.Snapshot, Values: map[string]contract.DataValue{"qty": {Kind: contract.Integer, Text: "17"}}})
		if got := run("SELECT qty FROM nyadb_plain WHERE id=1"); len(got.Rows) != 1 || got.Rows[0][0] != "17" {
			t.Fatal(got)
		}
		// An attribute update may change native secondary-index availability.
		// A fresh row observation must still permit the next supported update.
		page, err = r.Loader(ctx, p.ID, ns.Catalog, table, 0, 7)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = meta.TableMetadata(ctx, object); err != nil {
			t.Fatal(err)
		}
		full, err = r.RowReader(ctx, p.ID, ns.Catalog, table, *page.RowRefs[0])
		if err != nil {
			t.Fatal("volatile index status retired stable grant", err)
		}
		receipts["second_update"] = mutate(contract.DataEdit{Kind: "update", Original: full.Snapshot, Values: map[string]contract.DataValue{"qty": {Kind: contract.Integer, Text: "18"}}})
		if got := run("SELECT qty FROM nyadb_plain WHERE id=1"); got.Rows[0][0] != "18" {
			t.Fatal(got)
		}
	} else {
		if _, e := r.PreviewEdits(ctx, p.ID, ns.Catalog, table, []contract.DataEdit{{Kind: "update", Original: full.Snapshot, Values: map[string]contract.DataValue{"tags": {Text: "unsupported"}}}}); !errors.Is(e, contract.ErrUnsupported) {
			t.Fatal("percolate UPDATE became implicit REPLACE", e)
		}
		full.Values["query"] = contract.DataValue{Kind: contract.Text, Text: "@title world"}
		full.Values["filters"] = contract.DataValue{Kind: contract.Text, Text: "tag='a'"}
		receipts["replace"] = mutate(contract.DataEdit{Kind: "replace", Original: full.Snapshot, Values: full.Values})
		actual := run("SELECT query,tags,filters FROM " + table + " WHERE id=1")
		if !reflect.DeepEqual(actual.Rows, [][]string{{"@title world", long, "tag='a'"}}) {
			t.Fatal("full replacement changed original stored values", actual.Rows)
		}
		edit := contract.DataEdit{Kind: "insert", Values: map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: "3001"}, "query": {Kind: contract.Text, Text: "hello"}, "tags": {Kind: contract.Text, Text: "captured"}}}
		plan, e := r.PreviewEdits(ctx, p.ID, ns.Catalog, table, []contract.DataEdit{edit})
		if e != nil {
			t.Fatal(e)
		}
		defer plan.Close()
		edit.Values["tags"] = contract.DataValue{Text: "caller changed"}
		snapshot := plan.Snapshot()
		if snapshot.Object != object || snapshot.Presentation == nil || !strings.Contains(snapshot.NativeJSON, "without atomic compare-and-delete") {
			t.Fatal("original mode presentation", snapshot)
		}
		snapshot.Edits[0].Values["tags"] = contract.DataValue{Text: "snapshot changed"}
		inserted, e := r.SubmitEdits(ctx, p.ID, ns.Catalog, table, plan)
		if e != nil || !contract.DataWriteComplete(inserted, 1) {
			t.Fatal(inserted, e)
		}
		if actual = run("SELECT tags FROM " + table + " WHERE id=3001"); !reflect.DeepEqual(actual.Rows, [][]string{{"captured"}}) {
			t.Fatal("immutable preview changed", actual.Rows)
		}
		receipts["insert"] = inserted
		page, e = r.AdvancedLoader(ctx, p.ID, ns.Catalog, table, contract.DataOptions{Object: object, Limit: 1, FilterColumn: "id", FilterMode: "equal", FilterValue: "3001"})
		if e != nil || len(page.Rows) != 1 {
			t.Fatal(page, e)
		}
		deleteEdit := contract.DataEdit{Kind: "delete", Original: page.RowSnapshots[0]}
		deletePlan, e := r.PreviewEdits(ctx, p.ID, ns.Catalog, table, []contract.DataEdit{deleteEdit})
		if e != nil {
			t.Fatal(e)
		}
		defer deletePlan.Close()
		run("REPLACE INTO " + table + " (id,query,tags) VALUES (3001,'world','external')")
		conflict, e := r.SubmitEdits(ctx, p.ID, ns.Catalog, table, deletePlan)
		if !errors.Is(e, contract.ErrDataConflict) || conflict.Applied != 0 || conflict.Sequential.Statements[0].State != contract.DataWriteNotSent {
			t.Fatal("public original conflict lost", conflict, e)
		}
		if _, e = r.PreviewEdits(ctx, p.ID, ns.Catalog, table, []contract.DataEdit{deleteEdit}); !errors.Is(e, contract.ErrDataCommitUncertain) {
			t.Fatal("incomplete document permitted replay", e)
		}
		receipts["conflict"] = conflict
		fresh, e := contract.ComposeData(s).ReserveDocument(object)
		if e != nil {
			t.Fatal(e)
		}
		defer fresh.Close()
		r = fresh.Runtime()
		page, e = r.AdvancedLoader(ctx, p.ID, ns.Catalog, table, contract.DataOptions{Object: object, Limit: 1, FilterColumn: "id", FilterMode: "equal", FilterValue: "3001"})
		if e != nil || len(page.Rows) != 1 {
			t.Fatal(page, e)
		}
		receipts["delete"] = mutate(contract.DataEdit{Kind: "delete", Original: page.RowSnapshots[0]})
		if got := run("SELECT id FROM " + table + " WHERE id=3001"); len(got.Rows) != 0 {
			t.Fatal(got)
		}
	}
	f.Evidence(t, "public-mode-data.json", map[string]any{"mode": kind, "generation": s.Generation(), "object": object, "metadata": structure, "page": page, "beyond": beyond, "filtered": filtered, "info": info, "export_rows": exported, "field_units": len([]rune(complete)), "receipts": receipts})
}

func TestManticoreNativePublicModeOriginalWriteLossCancellationAndReplacement(t *testing.T) {
	f := manticorefixture.Read(t)
	plain := os.Getenv("NYADB_MANTICORE_PLAIN_IT") == "1"
	operations := []string{"insert", "replace", "delete"}
	if plain {
		operations = []string{"update"}
	}
	var evidence []map[string]any
	for _, operation := range operations {
		for _, failure := range []string{"drop", "cancel", "replacement"} {
			t.Run(operation+"/"+failure, func(t *testing.T) {
				ctx := context.Background()
				m := New()
				RegisterBuiltins(m, nil)
				defer m.Close()
				p := f.Profile(t, 9402)
				control, e := m.ConnectSession(ctx, f.Profile(t, 9403), f.Secret())
				if e != nil {
					t.Fatal(e)
				}
				q, e := control.(contract.QueryProvider).ReserveQuery(9402)
				if e != nil {
					t.Fatal(e)
				}
				defer q.Release()
				run := func(sql string) contract.SQLResult {
					t.Helper()
					out, e := q.Execute(ctx, "Manticore", sql)
					if e != nil {
						t.Fatal(sql, e)
					}
					return out
				}
				table, start := "nyadb_plain", 100
				if plain {
					defer run("UPDATE nyadb_plain SET qty=0 WHERE id=100")
					defer run("UPDATE nyadb_plain SET qty=1 WHERE id=101")
					defer run("UPDATE nyadb_plain SET qty=2 WHERE id=102")
				} else {
					table, start = fmt.Sprintf("nyadb_mode_loss94_%d", time.Now().UnixNano()), 1
					run("CREATE TABLE " + table + " (title text,tag string) type='pq'")
					defer run("DROP TABLE " + table)
					if operation != "insert" {
						run("INSERT INTO " + table + " (id,query,tags) VALUES (1,'hello','original'),(2,'hello','original'),(3,'hello','original')")
					}
				}
				gate := manticorefixture.NewPacketGate(t, f.Endpoint)
				proxied := manticorePublicGateProfile(t, p, gate)
				warm, e := m.ConnectSession(ctx, proxied, f.Secret())
				if e != nil {
					t.Fatal(e)
				}
				s, e := m.ConnectSession(ctx, proxied, f.Secret())
				if e != nil || s.Generation() <= warm.Generation() {
					t.Fatal("public generation", e)
				}
				object := m.Namespace(p.ID, "Manticore").Object("table", table)
				d, e := contract.ComposeData(s).ReserveDocument(object)
				if e != nil {
					t.Fatal(e)
				}
				defer d.Close()
				r := d.Runtime()
				var edits []contract.DataEdit
				var page *contract.DataPage
				if operation != "insert" {
					page, e = r.Loader(ctx, p.ID, "Manticore", table, int64(start-1), 3)
					if e != nil || len(page.Rows) != 3 {
						t.Fatal(page, e)
					}
				}
				for i := 0; i < 3; i++ {
					edit := contract.DataEdit{Kind: operation, Values: map[string]contract.DataValue{}}
					if operation == "insert" {
						edit.Values = map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: fmt.Sprint(start + i)}, "query": {Kind: contract.Text, Text: "hello"}, "tags": {Kind: contract.Text, Text: "applied"}}
					} else {
						full, e := r.RowReader(ctx, p.ID, "Manticore", table, *page.RowRefs[i])
						if e != nil {
							t.Fatal(e)
						}
						edit.Original = full.Snapshot
						if operation == "replace" {
							edit.Values = full.Values
							edit.Values["tags"] = contract.DataValue{Kind: contract.Text, Text: "applied"}
						}
						if operation == "update" {
							edit.Values["qty"] = contract.DataValue{Kind: contract.Integer, Text: "27"}
						}
					}
					edits = append(edits, edit)
				}
				plan, e := r.PreviewEdits(ctx, p.ID, "Manticore", table, edits)
				if e != nil {
					t.Fatal(e)
				}
				defer plan.Close()
				var native struct{ Statements []struct{ SQL string } }
				if e = json.Unmarshal([]byte(plan.Snapshot().NativeJSON), &native); e != nil || len(native.Statements) != 3 {
					t.Fatal("original plan statements", e)
				}
				mode := "hold"
				if failure == "drop" {
					mode = "drop"
				}
				observed := gate.Arm(native.Statements[1].SQL, mode)
				child, cancel := context.WithCancel(ctx)
				defer cancel()
				type response struct {
					out *contract.DataEditResult
					err error
				}
				done := make(chan response, 1)
				go func() { out, e := r.SubmitEdits(child, p.ID, "Manticore", table, plan); done <- response{out, e} }()
				packet := manticorePublicObserved(t, observed)
				if len(packet) < 5 || packet[4] != 0 {
					t.Fatal("actual original OK absent")
				}
				var replacement contract.Session
				if failure == "cancel" {
					cancel()
				} else if failure == "replacement" {
					replacement, e = m.ConnectSession(ctx, p, f.Secret())
					if e != nil {
						t.Fatal(e)
					}
				}
				var result response
				select {
				case result = <-done:
				case <-time.After(15 * time.Second):
					t.Fatal("original executor did not acknowledge")
				}
				out := result.out
				if !errors.Is(result.err, contract.ErrDataCommitUncertain) || out == nil || !out.CommitUncertain || !out.Incomplete || out.CommitConfirmed || out.Applied != 1 || out.Sequential.Object != object || len(out.Sequential.Statements) != 3 || out.Sequential.Statements[0].State != contract.DataWriteAcknowledged || out.Sequential.Statements[1].State != contract.DataWriteUnknown || out.Sequential.Statements[2].State != contract.DataWriteNotSent || gate.Calls() != 1 {
					t.Fatal("public original prefix/unknown/suffix", out, result.err)
				}
				original, _ := json.Marshal(out)
				gate.Resume()
				var actual contract.SQLResult
				switch operation {
				case "insert":
					actual = run("SELECT id,tags FROM " + table + " ORDER BY id ASC")
					if !reflect.DeepEqual(actual.Rows, [][]string{{"1", "applied"}, {"2", "applied"}}) {
						t.Fatal(actual.Rows)
					}
				case "replace":
					actual = run("SELECT id,tags FROM " + table + " ORDER BY id ASC")
					if !reflect.DeepEqual(actual.Rows, [][]string{{"1", "applied"}, {"2", "applied"}, {"3", "original"}}) {
						t.Fatal(actual.Rows)
					}
				case "delete":
					actual = run("SELECT id FROM " + table + " ORDER BY id ASC")
					if !reflect.DeepEqual(actual.Rows, [][]string{{"3"}}) {
						t.Fatal(actual.Rows)
					}
				case "update":
					actual = run("SELECT id,qty FROM " + table + " WHERE id>=100 AND id<=102 ORDER BY id ASC")
					if !reflect.DeepEqual(actual.Rows, [][]string{{"100", "27"}, {"101", "27"}, {"102", "2"}}) {
						t.Fatal(actual.Rows)
					}
				}
				if failure != "replacement" {
					if _, e = r.Count(ctx, p.ID, "Manticore", table); e != nil {
						t.Fatal(e)
					}
					if _, e = r.PreviewEdits(ctx, p.ID, "Manticore", table, edits); !errors.Is(e, contract.ErrDataCommitUncertain) {
						t.Fatal("readback enabled replay", e)
					}
					replacement, e = m.ConnectSession(ctx, p, f.Secret())
					if e != nil {
						t.Fatal(e)
					}
				}
				if _, e = r.SubmitEdits(ctx, p.ID, "Manticore", table, plan); !errors.Is(e, contract.ErrRevoked) {
					t.Fatal("original plan reached replacement", e)
				}
				if replacement.Generation() <= s.Generation() || m.Generation(control.ProfileID()) != control.Generation() {
					t.Fatal("generation/sibling changed")
				}
				s.Close()
				if !m.IsConnected(p.ID) {
					t.Fatal("old close retired replacement")
				}
				fresh, e := contract.ComposeData(replacement).ReserveDocument(object)
				if e != nil {
					t.Fatal(e)
				}
				defer fresh.Close()
				recovered, e := fresh.Runtime().Loader(ctx, p.ID, "Manticore", table, 0, 3)
				if e != nil || recovered.Object != object || gate.Calls() != 1 {
					t.Fatal("explicit recovery", e)
				}
				unchanged, _ := json.Marshal(out)
				if string(unchanged) != string(original) {
					t.Fatal("later reads repaired original unknown receipt")
				}
				evidence = append(evidence, map[string]any{"operation": operation, "failure": failure, "original": out, "actual": actual, "generation": s.Generation(), "replacement_generation": replacement.Generation(), "sibling_generation": control.Generation(), "native_dispatches": gate.Calls(), "recovered": recovered})
			})
		}
	}
	f.Evidence(t, "public-mode-recovery.json", evidence)
}
