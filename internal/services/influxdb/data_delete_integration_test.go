package influxdb

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// Line protocol is fixture setup, not an application write feature.
func seedDeleteNative(t *testing.T, cfg nativeCase, lines string) {
	t.Helper()
	c := openNative(t, cfg)
	req, e := http.NewRequest("POST", cfg.Config.Endpoint+cfg.Config.APIPath+"/write?db="+url.QueryEscape(cfg.Database)+"&precision=ns", strings.NewReader(lines))
	if e != nil {
		t.Fatal(e)
	}
	req.Header.Set("Content-Type", "text/plain")
	if cfg.Config.Auth == "basic" {
		req.SetBasicAuth(cfg.Config.Username, cfg.Secret)
	} else if cfg.Config.Auth == "token" {
		req.Header.Set("Authorization", "Token "+cfg.Secret)
	}
	resp, e := c.http.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatal("native fixture write", resp.StatusCode)
	}
}
func deletePage(t *testing.T, l *dataLease) *contract.DataPage {
	t.Helper()
	p, e := l.page(context.Background(), l.object.ProfileID, l.object.Catalog, l.object.Name, contract.DataOptions{Object: l.object, Limit: 100, SortColumn: "time"})
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func deleteEdit(page *contract.DataPage, row int) contract.DataEdit {
	return contract.DataEdit{Kind: "delete", Original: contract.CloneDataMutationSnapshot(contract.DataMutationSnapshot{Edits: []contract.DataEdit{{Original: page.RowSnapshots[row]}}}).Edits[0].Original}
}
func prepareDelete(t *testing.T, l *dataLease, edits []contract.DataEdit) contract.DataMutationPlan {
	t.Helper()
	p, e := l.previewDelete(context.Background(), l.object.ProfileID, l.object.Catalog, l.object.Name, edits)
	if e != nil {
		t.Fatal("native delete preview", e)
	}
	return p
}
func TestNativeInfluxDeleteOriginalTargets(t *testing.T) {
	fixture := native(t)
	ctx := context.Background()
	for _, cfg := range fixture.Cases {
		t.Run(cfg.Name, func(t *testing.T) {
			if cfg.Config.Version != 1 {
				_, l := dataNative(t, cfg, "grid156")
				r := l.Runtime()
				if r.PreviewEdits != nil || r.SubmitEdits != nil || r.Capabilities.EditableTables {
					t.Fatal("V2 deletion advertised")
				}
				evidence(t, fixture.Evidence, cfg.Name+"-delete157-unsupported", map[string]bool{"version2_rejected": true})
				return
			}
			name := "delete157_" + cfg.Name
			seedDeleteNative(t, cfg, fmt.Sprintf("%s,host=a,zone=east value=9007199254740993i,note=\"%s\" 1700000000000000001\n%s,host=b,zone=west value=2i 1700000000000000001\n%s,host=a,zone=west value=3i 1700000000000000001\n%s,host=a value=4i 1700000000000000001\n%s,host=a,zone=east value=5i 1700000000000000002\n%s,host=min,zone=edge value=6i -9223372036854775806\n%s,host=max,zone=edge value=7i 9223372036854775806\n", name, strings.Repeat("猫😀", 1200), name, name, name, name, name, name))
			_, l := dataNative(t, cfg, name)
			page := deletePage(t, l)
			if len(page.Rows) != 7 || page.Editable == nil || !*page.Editable || !slices.Equal(page.EditKinds, []string{"delete"}) {
				t.Fatal("delete-only page")
			}
			var edits []contract.DataEdit
			missing := -1
			for i := range page.Rows {
				host := dataValue(t, page, i, "host").Text
				zone := dataValue(t, page, i, "zone")
				stamp := dataValue(t, page, i, "time").Text
				if zone.Kind == contract.Null {
					missing = i
					if !page.ReadOnlyRows[i] {
						t.Fatal("incomplete tags writable")
					}
				}
				if host == "min" || host == "max" || host == "a" && zone.Text == "east" && stamp == "2023-11-14T22:13:20.000000001Z" {
					edits = append(edits, deleteEdit(page, i))
				}
			}
			if len(edits) != 3 || missing < 0 {
				t.Fatal("native fixture identity")
			}
			if p, e := l.previewDelete(ctx, 156, cfg.Database, name, []contract.DataEdit{deleteEdit(page, missing)}); e == nil || p != nil {
				t.Fatal("missing tags previewed")
			}
			if p, e := l.previewDelete(ctx, 156, cfg.Database, name, []contract.DataEdit{edits[0], edits[0]}); e == nil || p != nil {
				t.Fatal("duplicate target previewed")
			}
			invalid := contract.CloneDataMutationSnapshot(contract.DataMutationSnapshot{Edits: edits}).Edits
			invalid[0].Kind = "update"
			if p, e := l.previewDelete(ctx, 156, cfg.Database, name, invalid); e == nil || p != nil {
				t.Fatal("generic update previewed")
			}
			p := prepareDelete(t, l, edits)
			preview := p.Snapshot()
			p.Close()
			if r, e := l.submitDelete(ctx, 156, cfg.Database, name, p); e == nil || r != nil {
				t.Fatal("closed preview submitted")
			}
			p = prepareDelete(t, l, edits)
			external := p.Snapshot()
			external.Items[0].EntityID = "tampered"
			external.Edits[0].Original.Ref.Values[0][0] = 'x'
			r, e := l.submitDelete(ctx, 156, cfg.Database, name, p)
			if e != nil || !contract.DataWriteComplete(r, 3) || r.Applied != 3 || r.CommitConfirmed || r.CommitUncertain || r.Verified {
				t.Fatal("native original delete", e, r)
			}
			if r2, e := l.submitDelete(ctx, 156, cfg.Database, name, p); e == nil || r2 != nil {
				t.Fatal("delete replayed")
			}
			after := deletePage(t, l)
			if len(after.Rows) != 4 {
				t.Fatal("extra native points deleted", len(after.Rows))
			}
			for _, s := range r.Sequential.Statements {
				if s.AffectedRows != 0 || !s.AffectedRowsUnknown || s.State != contract.DataWriteAcknowledged {
					t.Fatal("invented affected count")
				}
			}
			evidence(t, fixture.Evidence, cfg.Name+"-delete157-original", map[string]any{"before": page, "preview": preview, "result": r, "after": after, "missing_tags_rejected": true, "closed_plan_rejected": true, "duplicate_rejected": true, "replay_rejected": true})
		})
	}
}
func TestNativeInfluxDeleteRejectsChangedAndAmbiguous(t *testing.T) {
	fixture := native(t)
	cfg := fixture.Cases[0]
	ctx := context.Background()
	for _, mode := range []string{"values", "schema", "page", "foreign", "collision", "escape", "names", "last"} {
		t.Run(mode, func(t *testing.T) {
			name := "delete157_guard_" + mode
			if mode == "names" {
				name += "\"中文"
			}
			lines := name + ",host=a value=1i 1700000000000000001\n" + name + ",host=b value=2i 1700000000000000002\n"
			if mode == "collision" {
				lines = name + ",shared=tag shared=\"field\",value=1i 1700000000000000001\n"
			}
			if mode == "escape" {
				lines = name + ",host=中文'\\\\tag value=1i 1700000000000000001\n"
			}
			if mode == "names" {
				lines = name + ",host\"标签=中文 value\"字段=1i 1700000000000000001\n"
			}
			if mode == "last" {
				lines = name + " value=1i 1700000000000000001\n"
			}
			seedDeleteNative(t, cfg, lines)
			_, l := dataNative(t, cfg, name)
			page := deletePage(t, l)
			edit := deleteEdit(page, 0)
			if mode == "collision" {
				if *page.Editable || !page.ReadOnlyRows[0] {
					t.Fatal("ambiguous columns writable")
				}
				if p, e := l.previewDelete(ctx, 156, cfg.Database, name, []contract.DataEdit{edit}); e == nil || p != nil {
					t.Fatal("ambiguous mutation")
				}
				evidence(t, fixture.Evidence, "delete157-guard-"+mode, map[string]any{"page": page, "rejected": true})
				return
			}
			if mode == "foreign" {
				_, other := dataNative(t, cfg, name)
				if p, e := other.previewDelete(ctx, 156, cfg.Database, name, []contract.DataEdit{edit}); e == nil || p != nil {
					t.Fatal("foreign original accepted")
				}
				evidence(t, fixture.Evidence, "delete157-guard-"+mode, map[string]bool{"rejected": true})
				return
			}
			p := prepareDelete(t, l, []contract.DataEdit{edit})
			if mode == "values" {
				seedDeleteNative(t, cfg, name+",host=a value=99i 1700000000000000001\n")
			}
			if mode == "schema" {
				seedDeleteNative(t, cfg, name+",host=c,added=tag value=3i 1700000000000000003\n")
			}
			if mode == "page" {
				deletePage(t, l)
			}
			r, e := l.submitDelete(ctx, 156, cfg.Database, name, p)
			if mode == "escape" || mode == "names" || mode == "last" {
				if e != nil || !contract.DataWriteComplete(r, 1) {
					t.Fatal("native exact escaped/last point", e)
				}
			} else if !errors.Is(e, contract.ErrDataConflict) {
				t.Fatal("stale original accepted", mode, e)
			}
			evidence(t, fixture.Evidence, "delete157-guard-"+mode, map[string]any{"result": r, "conflict": errors.Is(e, contract.ErrDataConflict)})
		})
	}
}
func TestNativeInfluxDeleteOriginalLossCancellationAndPartial(t *testing.T) {
	fixture := native(t)
	cfg := fixture.Fault
	ctx := context.Background()
	for _, mode := range []string{"loss", "cancel", "close", "disconnect", "timeout", "partial", "postloss", "postrewrite"} {
		t.Run(mode, func(t *testing.T) {
			name := "delete157_fault_" + mode
			seedDeleteNative(t, cfg, fmt.Sprintf("%s,host=a value=1i 1700000000000000001\n%s,host=b value=2i 1700000000000000002\n%s,host=c value=3i 1700000000000000003\n", name, name, name))
			originalConfig := cfg
			if mode == "timeout" {
				originalConfig.Config.RequestTimeoutSeconds = 1
			}
			s, l := dataNative(t, originalConfig, name)
			page := deletePage(t, l)
			edits := []contract.DataEdit{deleteEdit(page, 0), deleteEdit(page, 1), deleteEdit(page, 2)}
			p := prepareDelete(t, l, edits)
			child, cancel := context.WithCancel(ctx)
			defer cancel()
			type result struct {
				R *contract.DataEditResult
				E error
			}
			out := make(chan result, 1)
			go func() { r, e := l.submitDelete(child, 156, cfg.Database, name, p); out <- result{r, e} }()
			marker := filepath.Join(fixture.Evidence, "forward-delete-"+mode+".json")
			until := time.Now().Add(20 * time.Second)
			for {
				if _, e := os.Stat(marker); e == nil {
					break
				}
				if time.Now().After(until) {
					t.Fatal("original mutation not forwarded")
				}
				time.Sleep(time.Millisecond * 10)
			}
			switch mode {
			case "cancel":
				cancel()
			case "close":
				l.Close()
			case "disconnect":
				s.Close()
			}
			var got result
			select {
			case got = <-out:
			case <-time.After(20 * time.Second):
				t.Fatal("original executor did not acknowledge")
			}
			if got.E == nil || got.R == nil || !got.R.Incomplete {
				t.Fatal("failed original batch accepted")
			}
			acknowledged := 0
			if mode == "partial" || mode == "postloss" || mode == "postrewrite" {
				acknowledged = 1
			}
			if got.R.Applied != acknowledged || got.R.CommitUncertain == (mode == "postloss" || mode == "postrewrite") {
				t.Fatal("original prefix or uncertainty changed", got.R)
			}
			if mode != "close" && mode != "disconnect" {
				if r, e := l.submitDelete(ctx, 156, cfg.Database, name, p); e == nil || r != nil {
					t.Fatal("lost delete replayed")
				}
				if p, e := l.previewDelete(ctx, 156, cfg.Database, name, edits); !errors.Is(e, contract.ErrDataCommitUncertain) || p != nil {
					t.Fatal("unknown writes unlocked", e)
				}
			}
			raw, e := json.Marshal(got.R)
			if e != nil || !json.Valid(raw) {
				t.Fatal("original receipt lost")
			}
			evidence(t, fixture.Evidence, "delete157-fault-"+mode, got.R)
		})
	}
}

func TestNativeInfluxDeleteReadOnlyDenial(t *testing.T) {
	fixture := native(t)
	cfg := fixture.Cases[0]
	name := "delete157_denied"
	seedDeleteNative(t, cfg, name+",host=a value=1i 1700000000000000001\n")
	admin := openNative(t, cfg)
	password := rand.Text()
	for _, q := range []string{"CREATE USER readonly157 WITH PASSWORD '" + password + "'", "GRANT READ ON " + quoteIdentifier(cfg.Database) + " TO readonly157"} {
		if _, _, e := admin.InfluxQL(context.Background(), cfg.Database, q); e != nil {
			t.Fatal("create owned read-only account", e)
		}
	}
	cfg.Config.Username, cfg.Secret = "readonly157", password
	_, l := dataNative(t, cfg, name)
	page := deletePage(t, l)
	plan := prepareDelete(t, l, []contract.DataEdit{deleteEdit(page, 0)})
	result, e := l.submitDelete(context.Background(), 156, cfg.Database, name, plan)
	if e == nil || result == nil || !result.Incomplete || result.Applied != 0 || result.CommitUncertain || result.Sequential.Statements[0].State != contract.DataWriteFailed {
		t.Fatal("original permission denial not retained", e)
	}
	if len(deletePage(t, l).Rows) != 1 {
		t.Fatal("read-only deletion mutated point")
	}
	evidence(t, fixture.Evidence, "delete157-denied", result)
}
