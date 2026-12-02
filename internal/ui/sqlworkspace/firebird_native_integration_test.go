package sqlworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/driverstore"
	"github.com/nyakang/nyadb/internal/services/firebird"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

type firebirdSQLFixture struct {
	Archive, SHA256, Version, Directory, Host, Database string
	Port                                                int
}

func firebirdSQLSetup(t *testing.T) (firebirdSQLFixture, connections.FirebirdManagedConfig, firebird.Provider) {
	t.Helper()
	if os.Getenv("NYADB_FIREBIRD_IT") != "1" {
		t.Skip("requires owned real Firebird fixture")
	}
	var fixture firebirdSQLFixture
	raw, e := os.ReadFile(os.Getenv("NYADB_FIREBIRD_FIXTURE"))
	if e != nil || json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("missing fixture", e)
	}
	store, e := driverstore.New(filepath.Join(t.TempDir(), "drivers"))
	if e != nil {
		t.Fatal(e)
	}
	archive, e := os.Open(fixture.Archive)
	if e != nil {
		t.Fatal(e)
	}
	defer archive.Close()
	if _, e = store.Install(context.Background(), archive, fixture.SHA256); e != nil {
		t.Fatal(e)
	}
	started := func(pid int) error {
		stat, e := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if e != nil {
			return e
		}
		fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		if len(fields) < 20 {
			return fmt.Errorf("missing process identity")
		}
		record, _ := json.Marshal(map[string]any{"pid": pid, "start_ticks": fields[19]})
		f, e := os.OpenFile(filepath.Join(fixture.Directory, "processes.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		defer f.Close()
		_, e = f.Write(append(record, '\n'))
		return e
	}
	cfg := connections.FirebirdManagedConfig{Host: fixture.Host, Port: fixture.Port, Database: fixture.Database, Username: "SYSDBA", DriverVersion: fixture.Version, DriverSHA256: fixture.SHA256, ConnectTimeoutSeconds: 20, MaxConnections: 4, MetadataReserve: 1, PoolWaitMillis: 3000}
	// Race instrumentation includes complete package/JRE validation before launch.
	if os.Getenv("NYADB_FIREBIRD_RACE") == "1" {
		cfg.ConnectTimeoutSeconds = 120
	}
	var mu sync.Mutex
	provider := firebird.Provider{Store: store, Started: started, Observe: func(method string, r agentbridge.Receipt) {
		if r.RemoteError == nil {
			return
		}
		raw, e := json.Marshal(map[string]any{"method": method, "original": json.RawMessage(r.OriginalResponse())})
		if e != nil {
			t.Errorf("encode original error: %v", e)
			return
		}
		raw = []byte(strings.ReplaceAll(string(raw), os.Getenv("NYADB_FIREBIRD_PASSWORD"), "[redacted]"))
		mu.Lock()
		defer mu.Unlock()
		file, e := os.OpenFile(filepath.Join(fixture.Directory, "sql-error-receipts120.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			t.Errorf("record original error: %v", e)
			return
		}
		defer file.Close()
		if _, e = file.Write(append(raw, '\n')); e != nil {
			t.Errorf("record original error: %v", e)
		}
	}}
	return fixture, cfg, provider
}

func TestFirebirdNativeSQLWorkspaceEncodingRejectionAndRecovery(t *testing.T) {
	f, c, provider := firebirdSQLSetup(t)
	c.Charset = "GBK"
	native, err := provider.OpenManaged(context.Background(), 12020, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	defer native.Close()
	runtime := EngineRuntime(func(id int64) (contract.Session, error) {
		if id != native.ProfileID() || !native.Alive() {
			return nil, contract.ErrRevoked
		}
		return native, nil
	})
	s := New(Dependencies{Runtime: func() Runtime { return runtime }, Connected: runtime.IsConnected, QueryDialect: func(int64) string { return "firebird" }})
	defer s.CloseAll()
	d := s.Open(12020, "", native.ProfileID(), c.Database, false)
	wait := func(done func() bool) {
		t.Helper()
		until := time.Now().Add(30 * time.Second)
		for !done() && time.Now().Before(until) {
			s.Consume()
			time.Sleep(time.Millisecond)
		}
		s.Consume()
		if !done() {
			t.Fatal("original native SQL workspace did not settle")
		}
	}
	s.Prepare(d)
	wait(func() bool { return d.prepareResults == nil })
	if d.Error() != "" {
		t.Fatal(d.Error())
	}
	original := d.lease
	query := func(sql string) contract.SQLResult {
		t.Helper()
		r, e := original.Execute(context.Background(), c.Database, sql)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	attachment := query("SELECT CURRENT_CONNECTION FROM RDB$DATABASE").Sets[0].Rows[0][0].Text
	query("CREATE TABLE UI_ENCODING120(ID INTEGER PRIMARY KEY,TXT VARCHAR(80) CHARACTER SET UTF8)")
	const rejected = "INSERT INTO UI_ENCODING120 VALUES(1,'中文😀')"
	d.Editor.Buffer.Set(rejected)
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if d.Error() != firebird.ErrSQLTextEncoding.Error() || d.NeedsRecovery() || d.Editor.Buffer.String() != rejected || d.Result() == nil || !strings.Contains(d.Result().NativeJSON, "not_started") || d.lease != original {
		t.Fatal("encoding error lost text, original receipt or live lease", d.Error())
	}
	receipt := d.Result().NativeJSON
	if query("SELECT COUNT(*) FROM UI_ENCODING120").Sets[0].Rows[0][0].Text != "0" {
		t.Fatal("rejected original query wrote a row")
	}
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(); s.View(c, d); s.Modals(c) }, 1280, 800)
	capture := func(stage string) {
		t.Helper()
		for _, lang := range []string{"en", "zh-Hans"} {
			locale = lang
			tt.Frame()
			if stage == "rejected" && !tt.HasText(locales.Text(d.Error())) {
				t.Fatal("original encoding rejection is invisible", lang)
			}
			if stage == "rejected" {
				if e := tt.Click(locales.Text("原始执行回执")); e != nil {
					t.Fatal(e)
				}
				if s.nativeReceipt == nil || s.nativeReceipt.json != receipt {
					t.Fatal("receipt viewer replaced original encoding rejection")
				}
				if e := tt.Click(locales.Text("关闭")); e != nil {
					t.Fatal(e)
				}
				tt.Frame()
			}
			path := filepath.Join(f.Directory, lang+"-firebird-sql-encoding120-"+stage+".png")
			file, e := os.Create(path)
			if e != nil {
				t.Fatal(e)
			}
			e = png.Encode(file, tt.Image())
			ce := file.Close()
			if e != nil || ce != nil {
				t.Fatal(e, ce)
			}
		}
	}
	capture("rejected")
	d.Editor.Buffer.Set("INSERT INTO UI_ENCODING120 VALUES(2,'中文')")
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if d.Error() != "" || d.NeedsRecovery() {
		t.Fatal("original query executor failed to recover", d.Error())
	}
	d.Editor.Buffer.Set("SELECT ID,TXT FROM UI_ENCODING120")
	s.Run(nil, d)
	wait(func() bool { return !d.Loading() })
	if d.Error() != "" || d.Result() == nil || len(d.Result().Sets) != 1 || len(d.Result().Sets[0].Rows) != 1 || d.Result().Sets[0].Rows[0][0].Text != "2" || d.Result().Sets[0].Rows[0][1].Text != "中文" {
		t.Fatal("explicit query did not retain exact native data", d.Error())
	}
	if d.lease != original || query("SELECT CURRENT_CONNECTION FROM RDB$DATABASE").Sets[0].Rows[0][0].Text != attachment {
		t.Fatal("error recovery replaced the original attachment")
	}
	capture("recovered")
	evidence := map[string]any{"native_desktop": false, "original_sql_text_retained": true, "original_receipt": json.RawMessage(receipt), "not_started_no_write": true, "same_physical_executor_after_rejection": true, "explicit_representable_write": true, "exact_chinese_readback": true, "bilingual_error_and_recovered_frames": true}
	raw, e := json.MarshalIndent(evidence, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(f.Directory, "sql-workspace-encoding120.json"), raw, 0600); e != nil {
		t.Fatal(e)
	}
}
