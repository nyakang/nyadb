package shell

import (
	"context"
	"fmt"
	"net"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	"github.com/nyakang/nyadb/internal/testsupport/manticorefixture"
	"github.com/nyakang/nyadb/internal/ui/objectworkspace"
	"github.com/nyakang/nyadb/locales"
)

// These barriers delay completed builtin runtime results at the injected UI
// boundary. They never change snapshots, proofs, errors or original receipts.
type manticoreSchemaObservation struct {
	snapshot contract.SchemaDesignSnapshot
	outcome  contract.SchemaDesignOutcome
	err      error
}
type manticoreSchemaBarrier struct {
	kind     string
	observed chan manticoreSchemaObservation
	release  chan struct{}
	once     sync.Once
}

func (b *manticoreSchemaBarrier) resume() { b.once.Do(func() { close(b.release) }) }

type manticoreSchemaObserver struct {
	mu      sync.Mutex
	barrier *manticoreSchemaBarrier
}

func (o *manticoreSchemaObserver) arm(t *testing.T, kind string) *manticoreSchemaBarrier {
	b := &manticoreSchemaBarrier{kind: kind, observed: make(chan manticoreSchemaObservation, 1), release: make(chan struct{})}
	t.Cleanup(b.resume)
	o.mu.Lock()
	o.barrier = b
	o.mu.Unlock()
	return b
}
func (o *manticoreSchemaObserver) completed(ctx context.Context, kind string, v manticoreSchemaObservation) {
	o.mu.Lock()
	b := o.barrier
	if b != nil && b.kind == kind {
		o.barrier = nil
	} else {
		b = nil
	}
	o.mu.Unlock()
	if b == nil {
		return
	}
	b.observed <- v
	select {
	case <-b.release:
	case <-ctx.Done():
	}
}

type manticoreObservedSchemaProvider struct {
	contract.SchemaDesignDocumentsProvider
	observer *manticoreSchemaObserver
}

func (p manticoreObservedSchemaProvider) ReserveSchemaDesignDocument(r contract.SchemaDesignDocumentRequest) (contract.SchemaDesignDocumentLease, error) {
	l, err := p.SchemaDesignDocumentsProvider.ReserveSchemaDesignDocument(r)
	if err != nil {
		return nil, err
	}
	return manticoreObservedSchemaLease{l, p.observer}, nil
}

type manticoreObservedSchemaLease struct {
	contract.SchemaDesignDocumentLease
	observer *manticoreSchemaObserver
}

func (l manticoreObservedSchemaLease) Operations() contract.SchemaDesignOperations {
	ops := l.SchemaDesignDocumentLease.Operations()
	read, apply := ops.Snapshot, ops.Apply
	ops.Snapshot = func(ctx context.Context, target contract.SchemaDesignTarget) (contract.SchemaDesignSnapshot, error) {
		snapshot, err := read(ctx, target)
		l.observer.completed(ctx, "snapshot", manticoreSchemaObservation{snapshot: snapshot.Clone(), err: err})
		return snapshot, err
	}
	ops.Apply = func(ctx context.Context, r contract.SchemaDesignRequest) contract.SchemaDesignOutcome {
		out := apply(ctx, r)
		l.observer.completed(ctx, "apply", manticoreSchemaObservation{outcome: out.Clone()})
		return out
	}
	return ops
}

func TestManticoreNativePublicShellSchemaParkingUnknownAndRecovery(t *testing.T) {
	f := manticorefixture.Read(t)
	ctx := context.Background()
	s, _, profiles, _ := profileTestState(t)
	dbruntime.RegisterBuiltins(s.runtime, nil)
	gate := manticorefixture.NewPacketGate(t, f.Endpoint)
	p := f.Profile(t, 0)
	p.Name = "Schema original"
	host, port, err := net.SplitHostPort(gate.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	p.Host, p.Port = host, uint16(n)
	p, err = profiles.Create(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	sibling := f.Profile(t, 0)
	sibling.Name = "Schema sibling"
	sibling, err = profiles.Create(ctx, sibling)
	if err != nil {
		t.Fatal(err)
	}
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	if err = vault.Set(p.ID, "", f.Secret()); err != nil {
		t.Fatal(err)
	}
	if err = vault.Set(sibling.ID, "", f.Secret()); err != nil {
		t.Fatal(err)
	}
	s.SetCredentialVault(vault)
	s.loadProfiles()
	observer := &manticoreSchemaObserver{}
	deps := s.objectWorkspaceDependencies()
	provider := deps.SchemaDocumentsFor
	deps.SchemaDocumentsFor = func(id int64) (contract.SchemaDesignDocumentsProvider, error) {
		p, err := provider(id)
		if err != nil {
			return nil, err
		}
		return manticoreObservedSchemaProvider{p, observer}, nil
	}
	var events []objectworkspace.SchemaDesignEvent
	deliver := deps.SchemaDesigned
	deps.SchemaDesigned = func(services ui.Services, event objectworkspace.SchemaDesignEvent) {
		events = append(events, event)
		deliver(services, event)
	}
	s.objectWorkspace.CloseAll()
	s.objectWorkspace = objectworkspace.New(deps)
	i18n.SetLocaleFunc(func() string { return "zh-Hans" })
	defer i18n.SetLocaleFunc(nil)
	var services ui.Services
	tt := ui.NewTester(func(c *ui.Context) { services = c.Services(); s.View(c) }, 1280, 800)
	wait := func(done func() bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !done() && time.Now().Before(deadline) {
			tt.Frame()
			time.Sleep(time.Millisecond)
		}
		tt.Frame()
		if !done() {
			t.Fatal("public schema workbench did not settle")
		}
	}
	click := func(label string) {
		t.Helper()
		tt.Frame()
		if err := tt.Click(locales.Text(label)); err != nil {
			f.Screenshot(t, tt, "public-schema-click-failure")
			t.Fatal(label, err, tt.Texts())
		}
		tt.Frame()
	}
	observe := func(b *manticoreSchemaBarrier) manticoreSchemaObservation {
		t.Helper()
		var result manticoreSchemaObservation
		received := false
		wait(func() bool {
			if received {
				return true
			}
			select {
			case result = <-b.observed:
				received = true
				return true
			default:
				return false
			}
		})
		return result
	}
	// Allow the worker to enqueue its original completion and exercise multiple
	// actual UI consumption frames while that document/profile is inactive.
	parkedFrames := func(check func() bool) {
		t.Helper()
		for deadline := time.Now().Add(200 * time.Millisecond); time.Now().Before(deadline); {
			tt.Frame()
			if !check() {
				t.Fatal("inactive public schema document consumed or lost original completion")
			}
			time.Sleep(time.Millisecond)
		}
	}
	tt.Frame()
	s.selectProfileByName(sibling.Name)
	s.sessions.Connect(sibling, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(sibling.ID) != "连接中" })
	control, err := s.runtime.Session(sibling.ID)
	if err != nil {
		t.Fatal(err)
	}
	q, err := control.(contract.QueryProvider).ReserveQuery(9303)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	run := func(sql string) contract.SQLResult {
		t.Helper()
		v, err := q.Execute(ctx, "Manticore", sql)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	table := fmt.Sprintf("nyadb_shell_schema93_%d", time.Now().UnixNano())
	run("CREATE TABLE " + table + " (title text, qty integer)")
	defer run("DROP TABLE IF EXISTS " + table)
	run("INSERT INTO " + table + " (id,title,qty) VALUES (1,'original',7)")
	s.selectProfileByName(p.Name)
	for i := 0; i < 2; i++ {
		if i > 0 {
			s.sessions.Disconnect(p.ID)
		}
		s.sessions.Connect(p, services.Invalidate)
		wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
		if !s.runtime.IsConnected(p.ID) {
			t.Fatal("original profile did not connect")
		}
	}
	generation := s.runtime.Generation(p.ID)
	if generation < 2 {
		t.Fatal("public generation was not advanced")
	}
	read := observer.arm(t, "snapshot")
	s.openMySQLStructure(services, "Manticore", table, true)
	originalTab := s.currentTab()
	d := originalTab.object
	if d == nil || !d.DesignBusy() {
		t.Fatal("public designer did not start its original read")
	}
	loaded := observe(read)
	if loaded.err != nil || loaded.snapshot.Target.Generation != generation || len(loaded.snapshot.Schema.Table.Clauses) != 3 {
		t.Fatal("original public read", loaded.err)
	}
	s.selectProfileByName(sibling.Name)
	read.resume()
	parkedFrames(func() bool { return d.DesignBusy() && len(events) == 0 })
	s.selectProfileByName(p.Name)
	parkedFrames(func() bool { return d.DesignBusy() && s.currentTab().id != originalTab.id })
	s.selectTab(originalTab.id)
	wait(func() bool { return !d.DesignBusy() && !d.Loading() })
	_, originalFieldVisible := tt.Find(locales.Text("RT 字段名称 3"))
	if d.Error() != "" || !d.DesignMode() || !originalFieldVisible {
		t.Fatal("original structure did not reach its activated document", d.Error())
	}
	f.Screenshot(t, tt, "public-schema-read-activated")
	addColumn := func(index int, name string) {
		t.Helper()
		click("添加字段")
		click(fmt.Sprintf("RT 字段名称 %d", index))
		tt.Command("selectAll")
		tt.Type(name)
		tt.Frame()
		click("SQL 预览")
	}
	addColumn(4, "parked_public")
	write := observer.arm(t, "apply")
	click("确认执行结构 SQL")
	committed := observe(write).outcome
	if committed.State != "committed" || !committed.Verified || committed.Receipt.Original.Target.Generation != generation || len(run("DESCRIBE "+table).Rows) != 4 {
		t.Fatal("actual schema change or public original receipt missing", committed)
	}
	s.selectProfileByName(sibling.Name)
	write.resume()
	parkedFrames(func() bool {
		return d.DesignBusy() && d.DesignDirty() && d.SchemaDesignOriginalOutcome() == nil && len(events) == 0
	})
	s.selectProfileByName(p.Name)
	parkedFrames(func() bool { return d.DesignBusy() && len(events) == 0 && s.currentTab().id != originalTab.id })
	s.selectTab(originalTab.id)
	wait(func() bool { return !d.DesignBusy() && !d.Loading() })
	if d.Error() != "" || d.DesignDirty() || len(events) != 1 || !reflect.DeepEqual(d.SchemaDesignOriginalOutcome(), &committed) {
		t.Fatal("original successful receipt changed during parking", d.Error())
	}
	f.Screenshot(t, tt, "public-schema-write-activated")
	addColumn(5, "unknown_public")
	observed := gate.Arm("ALTER TABLE `"+table+"` ADD COLUMN `unknown_public` integer", "hold")
	click("确认执行结构 SQL")
	var packet []byte
	gotPacket := false
	wait(func() bool {
		if gotPacket {
			return true
		}
		select {
		case packet = <-observed:
			gotPacket = true
		default:
		}
		return gotPacket
	})
	if len(packet) < 5 || packet[4] != 0 {
		t.Fatal("original native schema OK missing")
	}
	click("取消")
	wait(func() bool { return !d.DesignBusy() })
	unknown := d.SchemaDesignOriginalOutcome()
	if unknown == nil || unknown.State != "uncertain" || unknown.Verified || !d.DesignDirty() || len(events) != 2 || gate.Calls() != 1 {
		t.Fatal("unknown public schema result lost", d.Error())
	}
	gate.Resume()
	if len(run("DESCRIBE "+table).Rows) != 5 || s.objectWorkspace.PrepareSchemaDesign(d) == nil || gate.Calls() != 1 {
		t.Fatal("unknown operation was absent or replayable")
	}
	target := unknown.Receipt.Original.Target
	if s.runtime.IsConnected(p.ID) || !s.runtime.IsConnected(sibling.ID) {
		t.Fatal("unknown schema result did not retire only its original public session")
	}
	observedTarget := target
	observedTarget.Object.ProfileID = sibling.ID
	observedTarget.Generation = control.Generation()
	actual, err := s.runtime.SchemaDesign(sibling.ID).Snapshot(ctx, observedTarget)
	if err != nil || len(actual.Schema.Table.Clauses) != 5 || !reflect.DeepEqual(unknown, d.SchemaDesignOriginalOutcome()) {
		t.Fatal("later actual read repaired the unknown receipt", err)
	}
	// Terminal session cleanup asks before disposing the original dirty design.
	// Keep editing long enough to inspect and copy its complete original receipt.
	if d.DesignLeavePending() {
		click("继续编辑")
	}
	click("原始结构回执")
	f.Screenshot(t, tt, "public-schema-original-unknown")
	s.removeTabs(func(candidate *tab) bool { return candidate.id == originalTab.id })
	if !d.DesignLeavePending() {
		t.Fatal("unknown schema document closed without an explicit leave decision")
	}
	click("保留草稿并离开")
	if s.findDocument(tabStructure, p.ID, "Manticore", "表", table) != nil {
		t.Fatal("explicit discarded document remained registered")
	}
	s.sessions.Disconnect(p.ID)
	s.sessions.Connect(p, services.Invalidate)
	wait(func() bool { return s.sessions.StatusFor(p.ID) != "连接中" })
	s.openMySQLStructure(services, "Manticore", table, true)
	recovered := s.currentTab().object
	if recovered == nil || recovered == d {
		t.Fatal("explicit schema recovery reused closed document")
	}
	wait(func() bool { return !recovered.DesignBusy() && !recovered.Loading() })
	_, recoveredFieldVisible := tt.Find(locales.Text("RT 字段名称 5"))
	if recovered.Error() != "" || recovered.DesignDirty() || recovered.SchemaDesignOriginalOutcome() != nil || !recoveredFieldVisible || gate.Calls() != 1 || s.runtime.Generation(p.ID) <= generation || s.runtime.Generation(sibling.ID) != control.Generation() {
		t.Fatal("explicit recovery replayed or changed sibling state", recovered.Error())
	}
	f.Screenshot(t, tt, "public-schema-explicit-recovery")
	f.Evidence(t, "public-shell-schema-recovery.json", map[string]any{"generation": generation, "recovery_generation": s.runtime.Generation(p.ID), "parked_read": loaded.snapshot, "parked_commit": committed, "unknown": unknown, "actual": actual, "events": events, "native_unknown_dispatches": gate.Calls(), "sibling_generation": control.Generation(), "explicit_recovery_without_replay": true})
}
