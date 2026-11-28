package dbruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
)

func TestManticoreNativePublicDistributedPagesCountsExportAndSources(t *testing.T) {
	f := manticorefixture.Read(t)
	if os.Getenv("NYADB_MANTICORE_REMOTE_ENDPOINT") == "" {
		t.Skip("requires owned second native Manticore node")
	}
	ctx := context.Background()
	m := New()
	RegisterBuiltins(m, nil)
	defer m.Close()
	p := f.Profile(t, 9601)
	warm, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.ConnectSession(ctx, p, f.Secret())
	if err != nil || s.Generation() <= warm.Generation() {
		t.Fatal(err)
	}
	remoteFixture := f
	remoteFixture.Endpoint = os.Getenv("NYADB_MANTICORE_REMOTE_ENDPOINT")
	remote, err := m.ConnectSession(ctx, remoteFixture.Profile(t, 9602), f.Secret())
	if err != nil {
		t.Fatal(err)
	}
	q, err := s.(contract.QueryProvider).ReserveQuery(9601)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	rq, err := remote.(contract.QueryProvider).ReserveQuery(9602)
	if err != nil {
		t.Fatal(err)
	}
	defer rq.Release()
	run := func(q contract.QueryLease, sql string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, "Manticore", sql)
		if e != nil {
			t.Fatal(sql, e)
		}
		return r
	}
	name := fmt.Sprintf("nyadb_dist96_%d", time.Now().UnixNano())
	a, b, c := name+"_a", name+"_b", name+"_c"
	for _, v := range []struct {
		q            contract.QueryLease
		name, fields string
	}{{q, a, "title text,qty integer"}, {rq, b, "title text,qty integer"}, {rq, c, "title text,other string"}} {
		run(v.q, "CREATE TABLE "+v.name+" ("+v.fields+")")
		defer run(v.q, "DROP TABLE "+v.name)
	}
	for start := 1; start <= 2008; start += 250 {
		var rows []string
		for id := start; id < start+250 && id <= 2008; id++ {
			title := fmt.Sprint("row ", id)
			if id == 1 {
				title = strings.Repeat("猫", 2050)
			}
			rows = append(rows, fmt.Sprintf("(%d,'%s',%d)", id, title, id%5))
		}
		run(q, "INSERT INTO "+a+" (id,title,qty) VALUES "+strings.Join(rows, ","))
	}
	run(rq, "INSERT INTO "+b+" (id,title,qty) VALUES (2008,'duplicate remote',8),(2009,'remote only',9)")
	run(rq, "INSERT INTO "+c+" (id,title,other) VALUES (2010,'different fields','other')")
	agent := os.Getenv("NYADB_MANTICORE_AGENT_ADDRESS")
	var evidence []map[string]any
	for _, spec := range []struct {
		name, options string
		rows, count   int
	}{{"healthy", "local='" + a + "' agent='" + agent + ":" + b + "'", 2009, 2010}, {"remote", "agent='" + agent + ":" + b + "'", 2, 2}, {"different", "local='" + a + "' agent='" + agent + ":" + c + "'", 2009, 2009}, {"partial", "local='" + a + "' agent='127.0.0.1:9:absent' agent_connect_timeout='100' agent_query_timeout='100'", 2008, 2008}} {
		t.Run(spec.name, func(t *testing.T) {
			table := name + "_" + spec.name
			run(q, "CREATE TABLE "+table+" type='distributed' "+spec.options)
			defer run(q, "DROP TABLE "+table)
			object := m.Namespace(p.ID, "Manticore").Object("table", table)
			metadata, err := s.(contract.MetadataProvider).TableMetadata(ctx, object)
			if err != nil || metadata.Engine != "distributed" || len(metadata.Columns) != 0 || metadata.Definition == "" || len(metadata.Definitions) != 2 {
				t.Fatal(metadata, err)
			}
			var sources contract.NativeMetadataObservation
			if json.Unmarshal([]byte(metadata.Definitions[0].SQL), &sources) != nil || len(sources.Result.Columns) != 2 || sources.Result.Columns[0].Name != "Agent" {
				t.Fatal(metadata)
			}
			lease, err := contract.ComposeData(s).ReserveDocument(object)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			r := lease.Runtime()
			page, err := r.Loader(ctx, p.ID, "Manticore", table, 0, 7)
			if err != nil || page.Object != object || len(page.Rows) != min(spec.rows, 7) || page.HasMore != (spec.rows > 7) || page.Editable == nil || *page.Editable || len(page.RowRefs) != 0 || len(page.RowSnapshots) != 0 || page.EditKinds == nil || len(page.EditKinds) != 0 || page.ReadNotice == "" || !json.Valid([]byte(page.NativeReadJSON)) {
				t.Fatal("distributed page", page, err)
			}
			if spec.name == "different" && !slices.Equal(page.Columns, []string{"id", "title"}) {
				t.Fatal("common native fields", page.Columns)
			}
			partial := spec.name == "partial"
			if (page.ReadWarning != "") != partial {
				t.Fatal("original page warning", page.ReadWarning)
			}
			if spec.name != "remote" && (!page.Rows[0][1].Truncated || len([]rune(page.Rows[0][1].Text)) != 1024) {
				t.Fatal("bounded preview", page.Rows[0][1])
			}
			count, err := r.CountObservation(ctx, p.ID, "Manticore", table)
			if err != nil || count.Value != int64(spec.count) || count.Label != "源匹配数（可能包含重复 ID）" || (count.Warning != "") != partial || !json.Valid([]byte(count.NativeJSON)) {
				t.Fatal(count, err)
			}
			if _, err = r.Count(ctx, p.ID, "Manticore", table); !errors.Is(err, contract.ErrUnsupported) {
				t.Fatal("legacy count mislabels source matches", err)
			}
			info, err := r.TableInfo(ctx, p.ID, "Manticore", table)
			if err != nil || info.Engine != "distributed" || info.EstimatedRows != nil {
				t.Fatal(info, err)
			}
			if _, err = r.PreviewEdits(ctx, p.ID, "Manticore", table, []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{"id": {Kind: contract.Integer, Text: "9999"}}}}); !errors.Is(err, contract.ErrUnsupported) {
				t.Fatal("distributed identity admitted a write", err)
			}
			var beyond *contract.DataPage
			if spec.rows > 1000 {
				beyond, err = r.Loader(ctx, p.ID, "Manticore", table, 1000, 7)
				if err != nil || beyond.Rows[0][0].Text != "1001" {
					t.Fatal(beyond, err)
				}
			}
			filtered, err := r.AdvancedLoader(ctx, p.ID, "Manticore", table, contract.DataOptions{Limit: 7, FilterColumn: "id", FilterMode: "equal", FilterValue: "2009"})
			if err != nil {
				t.Fatal("native filtered empty result", err)
			}
			want := 0
			if spec.name == "healthy" || spec.name == "remote" {
				want = 1
			}
			if len(filtered.Rows) != want {
				t.Fatal(filtered)
			}
			exported := 0
			var first []contract.DataValue
			err = r.Exporter(ctx, p.ID, "Manticore", table, contract.DataOptions{}, nil, func(values []contract.DataValue) error {
				exported++
				if first == nil {
					first = values
				}
				return nil
			})
			if partial {
				if err == nil || exported != 0 {
					t.Fatal("partial export marked complete", exported, err)
				}
			} else if err != nil || exported != spec.rows {
				t.Fatal("complete distinct native export", exported, err)
			}
			if !partial && spec.name != "remote" && len([]rune(first[1].Text)) != 2050 {
				t.Fatal("export truncated original field")
			}
			var jsonl bytes.Buffer
			if !partial {
				if err = r.JSONL(ctx, object, &jsonl); err != nil || bytes.Count(jsonl.Bytes(), []byte{'\n'}) != spec.rows {
					t.Fatal("JSONL", err)
				}
			}
			evidence = append(evidence, map[string]any{"case": spec.name, "generation": s.Generation(), "metadata": metadata, "page": page, "beyond": beyond, "filtered": filtered, "count": count, "info": info, "export_rows": exported, "jsonl_rows": bytes.Count(jsonl.Bytes(), []byte{'\n'})})
		})
	}
	f.Evidence(t, "public-distributed-reads.json", evidence)
}

func TestManticoreNativePublicDistributedReadLossAndOriginalRecovery(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	var evidence []map[string]any
	for _, failure := range []string{"drop", "cancel", "replacement"} {
		t.Run(failure, func(t *testing.T) {
			m := New()
			RegisterBuiltins(m, nil)
			defer m.Close()
			p := f.Profile(t, 9607)
			control, err := m.ConnectSession(ctx, f.Profile(t, 9608), f.Secret())
			if err != nil {
				t.Fatal(err)
			}
			q, err := control.(contract.QueryProvider).ReserveQuery(9608)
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
			name := fmt.Sprintf("nyadb_dist_loss96_%d", time.Now().UnixNano())
			table := name + "_dist"
			run("CREATE TABLE " + name + " (title text,qty integer)")
			defer run("DROP TABLE " + name)
			run("INSERT INTO " + name + " (id,title,qty) VALUES (1,'original',7)")
			run("CREATE TABLE " + table + " type='distributed' local='" + name + "'")
			defer run("DROP TABLE " + table)
			gate := manticorefixture.NewPacketGate(t, f.Endpoint)
			native, err := m.ConnectSession(ctx, manticorePublicGateProfile(t, p, gate), f.Secret())
			if err != nil {
				t.Fatal(err)
			}
			object := m.Namespace(p.ID, "Manticore").Object("table", table)
			lease, err := contract.ComposeData(native).ReserveDocument(object)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			r := lease.Runtime()
			cached, err := r.Loader(ctx, p.ID, "Manticore", table, 0, 7)
			if err != nil {
				t.Fatal(err)
			}
			original := cached.NativeReadJSON
			mode := "hold"
			if failure == "drop" {
				mode = "drop"
			}
			observed := gate.Arm("SELECT * FROM `Manticore`.`"+table+"` ORDER BY `id` ASC LIMIT 0,8 OPTION max_matches=8", mode)
			child, cancel := context.WithCancel(ctx)
			defer cancel()
			type response struct {
				page *contract.DataPage
				err  error
			}
			done := make(chan response, 1)
			go func() { page, err := r.Loader(child, p.ID, "Manticore", table, 0, 7); done <- response{page, err} }()
			packet := manticorePublicObserved(t, observed)
			if len(packet) < 5 || packet[4] != 3 {
				t.Fatal("original result columns not captured", packet)
			}
			var replacement contract.Session
			if failure == "cancel" {
				cancel()
			} else if failure == "replacement" {
				replacement, err = m.ConnectSession(ctx, p, f.Secret())
				if err != nil {
					t.Fatal(err)
				}
			}
			var out response
			select {
			case out = <-done:
			case <-time.After(15 * time.Second):
				t.Fatal("original distributed executor did not acknowledge")
			}
			if out.err == nil || out.page != nil || cached.NativeReadJSON != original || gate.Calls() != 1 {
				t.Fatal("failed read published/replaced original page", out.err)
			}
			gate.Resume()
			if _, err = r.Loader(ctx, p.ID, "Manticore", table, 0, 7); err == nil {
				t.Fatal("lost original owner reused")
			}
			if replacement == nil {
				replacement, err = m.ConnectSession(ctx, p, f.Secret())
				if err != nil {
					t.Fatal(err)
				}
			}
			fresh, err := contract.ComposeData(replacement).ReserveDocument(object)
			if err != nil {
				t.Fatal(err)
			}
			defer fresh.Close()
			recovered, err := fresh.Runtime().Loader(ctx, p.ID, "Manticore", table, 0, 7)
			if err != nil || recovered.Rows[0][2].Text != "7" || cached.NativeReadJSON != original || gate.Calls() != 1 {
				t.Fatal("recovery changed old receipt", err)
			}
			lease.Close()
			native.Close()
			if !m.IsConnected(p.ID) || m.Generation(control.ProfileID()) != control.Generation() {
				t.Fatal("original close retired sibling/replacement")
			}
			evidence = append(evidence, map[string]any{"failure": failure, "original": cached, "recovered": recovered, "generation": native.Generation(), "replacement_generation": replacement.Generation(), "original_dispatches": gate.Calls()})
		})
	}
	f.Evidence(t, "public-distributed-read-loss.json", evidence)
}
