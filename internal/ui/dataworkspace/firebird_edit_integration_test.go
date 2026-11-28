package dataworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

// This relay forwards actual Firebird traffic, including encrypted packets. The
// original statement receipt arms it before COMMIT, without fabricating replies.
type firebirdReplyRelay struct {
	listener       net.Listener
	target         string
	hold           atomic.Bool
	held           chan struct{}
	stop           chan struct{}
	mu             sync.Mutex
	closed         bool
	connections    []net.Conn
	workers        sync.WaitGroup
	once, heldOnce sync.Once
}

func newFirebirdReplyRelay(t *testing.T, target string) *firebirdReplyRelay {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	r := &firebirdReplyRelay{listener: l, target: target, held: make(chan struct{}), stop: make(chan struct{})}
	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		for {
			client, e := l.Accept()
			if e != nil {
				return
			}
			server, e := net.DialTimeout("tcp", target, 5*time.Second)
			if e != nil {
				client.Close()
				return
			}
			r.mu.Lock()
			if r.closed {
				r.mu.Unlock()
				client.Close()
				server.Close()
				return
			}
			r.connections = append(r.connections, client, server)
			r.workers.Add(2)
			r.mu.Unlock()
			go func() {
				defer r.workers.Done()
				defer client.Close()
				defer server.Close()
				_, _ = io.Copy(server, client)
			}()
			go func() {
				defer r.workers.Done()
				defer client.Close()
				defer server.Close()
				buffer := make([]byte, 65536)
				for {
					n, e := server.Read(buffer)
					if n > 0 {
						if r.hold.Load() {
							r.heldOnce.Do(func() { close(r.held) })
							<-r.stop
							return
						}
						if _, w := io.Copy(client, bytes.NewReader(buffer[:n])); w != nil {
							return
						}
					}
					if e != nil {
						return
					}
				}
			}()
		}
	}()
	return r
}
func (r *firebirdReplyRelay) Close() {
	r.once.Do(func() {
		r.mu.Lock()
		r.closed = true
		close(r.stop)
		r.listener.Close()
		for _, c := range r.connections {
			c.Close()
		}
		r.mu.Unlock()
		r.workers.Wait()
	})
}

func waitFirebirdGridWrite(t *testing.T, s *State, d *Document) {
	t.Helper()
	until := time.Now().Add(30 * time.Second)
	for (d.loading || d.edit.Busy) && time.Now().Before(until) {
		s.Consume(ui.Services{})
		time.Sleep(time.Millisecond)
	}
	s.Consume(ui.Services{})
	if d.loading || d.edit.Busy {
		t.Fatal("original Firebird grid request did not settle")
	}
}
func captureFirebirdWrite(t *testing.T, s *State, d *Document, directory, name string) {
	t.Helper()
	locale := "en"
	i18n.SetLocaleFunc(func() string { return locale })
	defer i18n.SetLocaleFunc(nil)
	tester := ui.NewTester(func(c *ui.Context) { theme.Apply(c); s.Consume(c.Services()); s.View(c, d); s.Modals(c) }, 1280, 800)
	for _, lang := range []string{"en", "zh-Hans"} {
		locale = lang
		tester.Frame()
		f, e := os.Create(filepath.Join(directory, lang+"-firebird-"+name+".png"))
		if e != nil {
			t.Fatal(e)
		}
		e = png.Encode(f, tester.Image())
		f.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
}

func TestFirebirdNativeSharedGridWritesParkingConflictAndUnknownCommit(t *testing.T) {
	f, c, provider := firebirdGridSetup(t)
	ctx := context.Background()
	admin, e := provider.OpenManaged(ctx, 10210, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
	if e != nil {
		t.Fatal(e)
	}
	defer admin.Close()
	q, e := admin.ReserveQuery(10210)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Release()
	sql := func(source string) contract.SQLResult {
		t.Helper()
		r, e := q.Execute(ctx, c.Database, source)
		if e != nil {
			t.Fatal(source, e)
		}
		return r
	}
	for _, fault := range []string{"confirmed", "lost", "cancel"} {
		t.Run(fault, func(t *testing.T) {
			table := "GridWrite102_" + fault
			audit := "GridAudit102_" + fault
			sql(`CREATE TABLE "` + table + `" ("id" INTEGER PRIMARY KEY,"label" VARCHAR(80) CHARACTER SET UTF8)`)
			sql(`INSERT INTO "` + table + `" VALUES(1,'original')`)
			sql(`CREATE TABLE "` + audit + `" ("id" INTEGER)`)
			sql(`CREATE TRIGGER "GridTrigger102_` + fault + `" FOR "` + table + `" ACTIVE AFTER UPDATE AS BEGIN INSERT INTO "` + audit + `" VALUES(NEW."id");END`)
			relay := newFirebirdReplyRelay(t, net.JoinHostPort(c.Host, strconv.Itoa(c.Port)))
			defer relay.Close()
			cfg := c
			cfg.Port = relay.listener.Addr().(*net.TCPAddr).Port
			var armed atomic.Bool
			writer := provider
			writer.Observe = func(method string, r agentbridge.Receipt) {
				if method == "write-statement" && armed.CompareAndSwap(true, false) {
					relay.hold.Store(true)
				}
			}
			current, e := writer.OpenManaged(ctx, 10211, cfg, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
			if e != nil {
				t.Fatal(e)
			}
			defer func() { relay.Close(); current.Close() }()
			active := Session{ProfileID: 10211, Generation: 1, Connected: true}
			s := New(Dependencies{Session: func() Session { return active }, RuntimeFor: func(id int64) Runtime { return contract.ComposeData(current) }})
			defer s.CloseAll()
			object := current.Namespace("").Object("table", table)
			d := s.OpenObject(1, object, current.Capabilities())
			s.Load(ui.Services{}, d, false)
			waitFirebirdGridWrite(t, s, d)
			if d.err != "" || d.page == nil {
				t.Fatal("native grid load", d.err)
			}
			d.edit.Batch = true
			s.beginMySQLCellEdit(ui.Services{}, d, 0, 1, false)
			if d.edit.Editor == nil {
				t.Fatal("native editor missing")
			}
			d.edit.Editor.Text = "saved 猫"
			s.finishMySQLCellEdit(d, true)
			cached := d.page
			if fault != "confirmed" {
				armed.Store(true)
			}
			s.saveMySQLData(ui.Services{}, d)
			if !d.edit.Busy {
				t.Fatal("write not dispatched", d.edit.Err)
			}
			if fault == "confirmed" {
				var original mysqlEditResult
				select {
				case original = <-d.edit.Results:
				case <-time.After(30 * time.Second):
					t.Fatal("save stalled")
				}
				if original.Err != nil || original.Saved == nil || !original.Saved.CommitConfirmed {
					t.Fatal("native commit", original.Err)
				}
				out := make(chan mysqlEditResult, 1)
				out <- original
				d.edit.Results = out
				active.ProfileID = 10299
				s.Consume(ui.Services{})
				if !d.edit.Busy || len(d.edit.Drafts) != 1 || d.nativeReceipt.JSON != "" || d.page != cached {
					t.Fatal("parked write consumed by foreign profile")
				}
				active.ProfileID = 10211
				waitFirebirdGridWrite(t, s, d)
				if d.edit.Err != "" || mysqlDataHasDraft(d) || d.page.Rows[0][1].Text != "saved 猫" || d.nativeReceipt.JSON != original.Saved.NativeJSON {
					t.Fatal("commit publication", d.edit.Err)
				}
				captureFirebirdWrite(t, s, d, f.Directory, "confirmed-write")
				d.nativeReceipt.Open = true
				captureFirebirdWrite(t, s, d, f.Directory, "commit-receipt")
				d.nativeReceipt.Open = false
				s.beginMySQLCellEdit(ui.Services{}, d, 0, 1, false)
				d.edit.Editor.Text = "draft"
				s.finishMySQLCellEdit(d, true)
				sql(`UPDATE "` + table + `" SET "label"='external' WHERE "id"=1`)
				s.saveMySQLData(ui.Services{}, d)
				waitFirebirdGridWrite(t, s, d)
				if d.edit.Err == "" || len(d.edit.Drafts) != 1 || d.edit.Uncertain != nil {
					t.Fatal("conflict lost draft", d.edit.Err)
				}
				captureFirebirdWrite(t, s, d, f.Directory, "write-conflict")
				s.discardMySQLData(d)
				s.Load(ui.Services{}, d, true)
				waitFirebirdGridWrite(t, s, d)
				s.beginMySQLCellEdit(ui.Services{}, d, 0, 1, false)
				d.edit.Editor.Text = "retired receipt"
				s.finishMySQLCellEdit(d, true)
				s.saveMySQLData(ui.Services{}, d)
				select {
				case original = <-d.edit.Results:
				case <-time.After(30 * time.Second):
					t.Fatal("late save stalled")
				}
				if original.Err != nil || !original.Saved.CommitConfirmed {
					t.Fatal(original.Err)
				}
				out = make(chan mysqlEditResult, 1)
				out <- original
				d.edit.Results = out
				cached = d.page
				active.Generation++
				waitFirebirdGridWrite(t, s, d)
				if d.page != cached || len(d.edit.Drafts) != 1 || d.edit.Uncertain == nil || d.nativeReceipt.JSON != original.Saved.NativeJSON {
					t.Fatal("old generation write lost original evidence")
				}
				s.saveMySQLData(ui.Services{}, d)
				if d.edit.Busy {
					t.Fatal("retired write replayed")
				}
			} else {
				select {
				case <-relay.held:
				case <-time.After(15 * time.Second):
					t.Fatal("actual commit reply was not withheld")
				}
				// An independent attachment proves that COMMIT reached the server while the
				// original writer still has no acknowledgement. The audit detects replay.
				if sql(`SELECT "label" FROM "` + table + `" WHERE "id"=1`).Sets[0].Rows[0][0].Text != "saved 猫" {
					t.Fatal("server commit not independently observed")
				}
				select {
				case <-d.edit.Results:
					t.Fatal("held commit prematurely acknowledged")
				default:
				}
				if fault == "cancel" {
					s.stopMySQLDataEdit(d)
					if !d.edit.Busy || d.edit.Results == nil {
						t.Fatal("cancel settled before original executor")
					}
				}
				relay.Close()
				waitFirebirdGridWrite(t, s, d)
				if d.edit.Uncertain == nil || !d.edit.Uncertain.CommitUncertain || len(d.edit.Drafts) != 1 || d.page != cached || !json.Valid([]byte(d.nativeReceipt.JSON)) {
					t.Fatal("unknown commit lost draft/receipt", d.edit.Err)
				}
				original := d.nativeReceipt.JSON
				var receipt struct {
					Statements []json.RawMessage
					Commit     *struct {
						Receipt  agentbridge.Receipt
						Original json.RawMessage
					}
				}
				if json.Unmarshal([]byte(original), &receipt) != nil || len(receipt.Statements) != 1 || receipt.Commit == nil || !receipt.Commit.Receipt.Dispatched || receipt.Commit.Receipt.RemoteError == nil {
					t.Fatal("original native commit error missing")
				}
				s.saveMySQLData(ui.Services{}, d)
				if d.edit.Busy {
					t.Fatal("unknown commit replayed")
				}
				captureFirebirdWrite(t, s, d, f.Directory, "unknown-"+fault)
				current.Close()
				current, e = provider.OpenManaged(ctx, 10211, c, os.Getenv("NYADB_FIREBIRD_PASSWORD"))
				if e != nil {
					t.Fatal(e)
				}
				active.Generation++
				// Explicit reconnect only restores reads. A later row match cannot establish
				// the old transaction's outcome or authorize another write in its document.
				observed, e := current.DataReads().Loader(ctx, 10211, c.Database, table, 0, 10)
				if e != nil || observed.Rows[0][1].Text != "saved 猫" {
					t.Fatal("explicit recovery read", e)
				}
				verified, e := current.DataEdits().Verify(ctx, 10211, c.Database, table, d.edit.Uncertain)
				if e != nil || verified.Status != "indeterminate" {
					t.Fatal("later read confirmed old transaction", e)
				}
				s.saveMySQLData(ui.Services{}, d)
				if d.edit.Busy || d.nativeReceipt.JSON != original {
					t.Fatal("recovery replayed write/replaced receipt")
				}
				if sql(`SELECT COUNT(*) FROM "` + audit + `"`).Sets[0].Rows[0][0].Text != "1" {
					t.Fatal("trigger executed more than once")
				}
				if e = os.WriteFile(filepath.Join(f.Directory, "grid-unknown-"+fault+"102.json"), []byte(original), 0600); e != nil {
					t.Fatal(e)
				}
			}
			s.Close(d)
			if d.page != nil || d.nativeReceipt.JSON != "" || d.edit.Results != nil {
				t.Fatal("closed document retained caches")
			}
		})
	}
	report, _ := json.Marshal(map[string]any{"confirmed_parked": true, "conflict_drafts": true, "retired_generation": true, "live_commit_reply_withheld": true, "lost_and_cancel_unknown": true, "explicit_recovery_no_replay": true, "bilingual_headless": true, "native_desktop": false})
	if e = os.WriteFile(filepath.Join(f.Directory, "grid-edits102.json"), report, 0600); e != nil {
		t.Fatal(e)
	}
}
