package sqlworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nyakang/nyadb/internal/services/queries"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

type Files struct {
	OpenReader func(string) (io.ReadCloser, error)

	WriteStream func(string, func(io.Writer) error) error
	OpenPath    func() (string, error)
	SavePath    func(string) (string, error)
	Read        func(string) (string, error)
	Write       func(string, string) error
}
type ioResult struct {
	assetOpen        func(queries.Named)
	kind, path, text string
	named            queries.Named
	workspace        queries.Workspace
	names            []queries.Named
	catalogs         []queries.Catalog
	before           queries.Named
	profile          int64
	deleted          string
	assetToken       uint64
	revision         uint64
	err              error
}

func (s *State) PersistenceLoading() bool { return s.persistence.loading }

// A host that cannot restore a loaded snapshot must prevent autosave from
// replacing the retained encrypted scene with its fallback presentation.
func (s *State) RejectWorkspaceRestore(err error) {
	s.persistence.blocked = true
	s.report(persistenceError(err))
}

type ioJob struct {
	doc  *Document
	out  <-chan ioResult
	next func(ui.Services)
}
type persistence struct {
	graphLeaveDoc     *Document
	graphLeaveNext    func(ui.Services)
	closed            bool
	timer             *time.Timer
	savedRevision     uint64
	flushNext         func(ui.Services)
	awaitClose        func(ui.Services)
	explainDoc        *Document
	explainSQL        string
	explainSource     string
	explainOpen       bool
	store             *queries.Store
	files             Files
	jobs              []*ioJob
	names             []queries.Named
	revision          uint64
	observed          bool
	changed           time.Time
	pending           <-chan ioResult
	loading           bool
	blocked           bool
	restored          func(queries.Workspace)
	nameOpen          bool
	name              string
	nameDoc           *Document
	guardDoc          *Document
	guardNext         func(ui.Services)
	exitOpen, keeping bool
	exitNext          func(ui.Services)
	lastWorkspace     queries.Workspace
	catalogs          map[int64]queries.Catalog
	assets            map[int64]*assetBrowser
	assetBusy         map[string]bool
	catalogBusy       map[int64]bool
	assetScope        int64
	assetDialog       *assetDialog
	assetMenu         *assetMenuScope
	assetGroupMenu    *assetMenuScope
	assetSequence     uint64
	assetsRefreshing  bool
}

func (d *Document) Name() string {
	if d.name != "" {
		return d.name
	}
	if d.dynamodb() {
		return fmt.Sprintf("DynamoDB %d", d.id)
	}
	if d.commandDialect == "milvus" {
		return fmt.Sprintf("Milvus REST %d", d.id)
	}
	return d.queryText(fmt.Sprintf("SQL %d", d.id))
}
func (d *Document) Dirty() bool { return d.Editor != nil && d.Editor.Buffer.String() != d.savedText }
func (s *State) SetPersistence(store *queries.Store, files Files, restored func(queries.Workspace)) {
	s.persistence.store, s.persistence.files, s.persistence.restored = store, files, restored
	s.loadHistory()
	if store == nil {
		return
	}
	s.persistence.loading = true
	s.startIO(nil, nil, func() ioResult {
		w, e := store.LoadWorkspace(context.Background())
		if e != nil {
			return ioResult{kind: "load", err: e}
		}
		names, e := store.ListNamed(context.Background(), 0)
		if e != nil {
			return ioResult{kind: "load", err: e}
		}
		catalogs, e := store.ListCatalogs(context.Background())
		return ioResult{kind: "load", workspace: w, names: names, catalogs: catalogs, err: e}
	})
}
func (s *State) RestoreDocument(snapshot queries.Document) *Document {
	if snapshot.QueryID != "" {
		found := false
		for _, n := range s.persistence.names {
			if n.ID == snapshot.QueryID && n.ProfileID == snapshot.ProfileID {
				found = true
				break
			}
		}
		if !found && s.persistence.store != nil && !s.persistence.loading && !s.persistence.blocked {
			snapshot.QueryID, snapshot.Name, snapshot.SavedText, snapshot.NamedRevision = "", "", "", 0
		}
	}
	d := s.Open(snapshot.ID, snapshot.Text, 0, "", false)
	d.name, d.path, d.queryID, d.savedText = snapshot.Name, snapshot.Path, snapshot.QueryID, snapshot.SavedText
	d.revision = snapshot.Revision
	d.namedRevision = snapshot.NamedRevision
	d.recoveryProfile, d.recoverySchema = snapshot.ProfileID, snapshot.Database
	s.applyQueryDialect(d, snapshot.ProfileID)
	s.restoreQueryLanguage(d, snapshot.QueryLanguage)
	d.recoveryCatalog, d.recoveryNamespaceSchema = snapshot.Catalog, snapshot.Schema
	if snapshot.Catalog == "" && snapshot.Schema == "" {
		d.recoveryNamespaceSchema = snapshot.Database
		if s.deps.Namespace != nil {
			n := s.deps.Namespace(snapshot.ProfileID, snapshot.Database)
			d.recoveryCatalog, d.recoveryNamespaceSchema = n.Catalog, n.Schema
		}
	}
	d.recoveryNeeded = snapshot.ProfileID > 0
	d.Editor.Select(max(0, min(snapshot.Anchor, len(snapshot.Text))), max(0, min(snapshot.Cursor, len(snapshot.Text))))
	var p resultPresentation
	if json.Unmarshal(snapshot.Presentation, &p) == nil && p.Version == 1 {
		d.resultLayouts, d.resultPreferences = p.Layouts, p.Preferences
	} else {
		_ = json.Unmarshal(snapshot.Presentation, &d.resultLayouts)
	}
	return d
}
func (s *State) Snapshot(active uint64, order []uint64) queries.Workspace {
	w := queries.Workspace{ActiveID: active}
	for _, id := range order {
		d := s.documents[id]
		if d == nil || d.preview || d.closed || d.Editor == nil {
			continue
		}
		version := d.Editor.Buffer.Version()
		if d.bufferVersion != version {
			d.bufferVersion = version
			d.revision++
			d.text = d.Editor.Buffer.String()
		}
		profile, db := d.profileID, d.database
		if d.recoveryNeeded {
			profile, db = d.recoveryProfile, d.recoverySchema
		}
		d.rememberResultLayouts()
		presentation, _ := json.Marshal(resultPresentation{Version: 1, Layouts: d.resultLayouts, Preferences: d.resultPreferences})
		selection := d.Editor.Selection()
		n := d.Namespace()
		w.Documents = append(w.Documents, queries.Document{QueryLanguage: d.queryLanguage, Catalog: n.Catalog, Schema: n.Schema, Presentation: presentation, ID: id, QueryID: d.queryID, Name: d.name, Path: d.path, Text: d.text, SavedText: d.savedText, ProfileID: profile, Database: db, Cursor: selection.Head, Anchor: selection.Anchor, Revision: d.revision, NamedRevision: d.namedRevision})
	}
	return w
}

// Observe runs on the UI thread. Only immutable snapshots reach a worker.
func (s *State) Observe(active uint64, order []uint64) {
	p := &s.persistence
	if p.store == nil || p.loading || p.blocked || p.closed {
		return
	}
	s.ObserveWorkspace(s.Snapshot(active, order))
}
func (s *State) ObserveWorkspace(w queries.Workspace) {
	p := &s.persistence
	if p.store == nil || p.loading || p.blocked || p.closed {
		return
	}
	if !p.observed || !sameWorkspace(w, p.lastWorkspace) {
		p.observed = true
		p.keeping = false
		p.revision++
		p.changed = time.Now()
		p.lastWorkspace = queries.CloneWorkspace(w)
		p.lastWorkspace.Revision = p.revision
		invalidate := s.Invalidate
		if invalidate != nil {
			if p.timer != nil {
				p.timer.Stop()
			}
			p.timer = time.AfterFunc(500*time.Millisecond, invalidate)
		}
	}
	if p.pending == nil && p.changed != (time.Time{}) && time.Since(p.changed) >= 500*time.Millisecond {
		s.saveWorkspace(nil)
	}
}

// Text comes from the buffer-version cache and remains immutable. Comparing
// unchanged snapshots reuses those strings without encoding or copying SQL.
func sameWorkspace(a, b queries.Workspace) bool {
	a.Revision, b.Revision = 0, 0
	return reflect.DeepEqual(a, b)
}

func (s *State) saveWorkspace(next func(ui.Services)) {
	p := &s.persistence
	if p.store == nil || p.blocked {
		return
	}
	if next != nil {
		p.flushNext = next
	}
	if p.pending != nil {
		return
	}
	if p.revision <= p.savedRevision {
		if p.flushNext != nil {
			ch := make(chan ioResult, 1)
			ch <- ioResult{kind: "workspace", revision: p.savedRevision}
			p.jobs = append(p.jobs, &ioJob{out: ch})
		}
		return
	}
	w := p.lastWorkspace
	w.Revision = p.revision
	p.changed = time.Time{}
	store := p.store
	s.startIO(nil, nil, func() ioResult {
		return ioResult{kind: "workspace", revision: w.Revision, err: store.SaveWorkspace(context.Background(), w)}
	})
	p.pending = s.persistence.jobs[len(s.persistence.jobs)-1].out
}
func (s *State) startIO(d *Document, next func(ui.Services), work func() ioResult) {
	ch := make(chan ioResult, 1)
	s.persistence.jobs = append(s.persistence.jobs, &ioJob{doc: d, out: ch, next: next})
	invalidate := s.Invalidate
	go func() {
		ch <- work()
		if invalidate != nil {
			invalidate()
		}
	}()
}
func (s *State) OpenFile(d *Document) {
	f := s.persistence.files
	if f.OpenPath == nil || f.Read == nil || d == nil || d.closed || d.saving {
		return
	}
	if d.Dirty() {
		s.GuardLeave(d, func(_ ui.Services) { s.OpenFile(d) })
		return
	}
	revision := d.Editor.Buffer.Version()
	s.startIO(d, nil, func() ioResult {
		path, e := f.OpenPath()
		if e != nil || path == "" {
			return ioResult{kind: "open", err: e, revision: revision}
		}
		text, e := f.Read(path)
		return ioResult{kind: "open", path: path, text: text, revision: revision, err: e}
	})
}
func (s *State) Save(d *Document, asFile bool, next func(ui.Services)) {
	if d == nil || d.Editor == nil || d.closed || d.saving {
		return
	}
	if d.queryID != "" && s.persistence.assetBusy[d.queryID] {
		return
	}
	text, revision := d.Editor.Buffer.String(), d.Editor.Buffer.Version()
	f := s.persistence.files
	if asFile || d.path != "" {
		if f.Write == nil {
			return
		}
		path := d.path
		name := d.Name() + ".sql"
		if d.influxDB() || d.commandDialect == "milvus" || d.dynamodb() {
			name = d.Name() + "." + d.commandDialect
		}
		if d.cypher() {
			name = d.Name() + ".cypher"
		}
		if d.metricsQL() {
			name = d.Name() + ".metricsql"
		}
		if d.cql() {
			name = d.Name() + ".cql"
		}
		d.saving = true
		s.startIO(d, next, func() ioResult {
			var e error
			if asFile || path == "" {
				if f.SavePath == nil {
					return ioResult{kind: "save", err: fmt.Errorf("SQL file picker unavailable")}
				}
				path, e = f.SavePath(name)
			}
			if e == nil && path != "" {
				e = f.Write(path, text)
			}
			return ioResult{kind: "save", path: path, text: text, revision: revision, err: e}
		})
		return
	}
	if s.persistence.store == nil || s.persistence.blocked {
		s.Save(d, true, next)
		return
	}
	if d.queryID == "" {
		s.persistence.nameOpen = true
		s.persistence.nameDoc = d
		s.persistence.name = d.Name()
		if next != nil {
			s.persistence.guardNext = next
		}
		return
	}
	n := queries.Named{QueryLanguage: d.queryLanguage, ID: d.queryID, Name: d.name, Text: text, ProfileID: d.profileID, Database: d.database, Revision: d.namedRevision + 1}
	if d.recoveryNeeded {
		n.ProfileID, n.Database = d.recoveryProfile, d.recoverySchema
	}
	store := s.persistence.store
	d.saving = true
	s.startIO(d, next, func() ioResult {
		return ioResult{kind: "named", named: n, text: text, revision: revision, err: store.SaveNamed(context.Background(), n)}
	})
}
func (s *State) OpenNamed(d *Document, n queries.Named) {
	if d == nil || d.Editor == nil || d.closed || d.loading || d.saving {
		return
	}
	if d.Dirty() {
		s.GuardLeave(d, func(_ ui.Services) { s.OpenNamed(d, n) })
		return
	}
	originalLanguage := d.queryLanguage
	d.Editor.Select(0, d.Editor.Buffer.Len())
	d.Editor.Insert(n.Text)
	d.name, d.queryID, d.savedText, d.path = n.Name, n.ID, n.Text, ""
	s.applyQueryDialect(d, n.ProfileID)
	s.restoreQueryLanguage(d, n.QueryLanguage)
	d.namedRevision = n.Revision
	if d.profileID != n.ProfileID || d.database != n.Database || d.recoveryNeeded || originalLanguage != d.queryLanguage {
		s.dispose(d)
		d.profileID, d.database = 0, ""
		d.recoveryProfile, d.recoverySchema = n.ProfileID, n.Database
		d.recoveryCatalog, d.recoveryNamespaceSchema = "", n.Database
		if s.deps.Namespace != nil {
			ns := s.deps.Namespace(n.ProfileID, n.Database)
			d.recoveryCatalog, d.recoveryNamespaceSchema = ns.Catalog, ns.Schema
		}
		d.recoveryNeeded = true
		if d.queryRecovery == nil {
			d.result = nil
		}
	}
}
func (s *State) Named(profile int64) []queries.Named {
	var out []queries.Named
	for _, n := range s.persistence.names {
		if n.ProfileID == profile {
			out = append(out, n)
		}
	}
	return out
}
func (s *State) consumeIO(services ui.Services) {
	p := &s.persistence
	if p.closed {
		return
	}
	jobs := p.jobs
	p.jobs = nil
	var kept []*ioJob
	for _, job := range jobs {
		select {
		case r := <-job.out:
			s.consumeAssetIO(r)
			if job.doc != nil && (r.kind == "save" || r.kind == "named") {
				job.doc.saving = false
			}
			if job.out == p.pending {
				p.pending = nil
			}
			if r.kind == "load" {
				p.loading = false
				if r.err == nil {
					p.blocked = false
					p.revision = r.workspace.Revision
					p.savedRevision = r.workspace.Revision
					p.names = r.names
					p.catalogs = make(map[int64]queries.Catalog)
					for _, catalog := range r.catalogs {
						p.catalogs[catalog.ProfileID] = catalog
					}
					if p.restored != nil {
						p.restored(r.workspace)
					}
				} else {
					p.blocked = true
				}
			}
			if r.err != nil {
				s.report(persistenceError(r.err))
				if job.doc != nil && !job.doc.closed {
					job.doc.err = persistenceError(r.err)
				}
				if r.kind == "workspace" {
					p.blocked = true
				}
				continue
			}
			if r.kind == "open_asset_reference" && r.assetOpen != nil {
				r.assetOpen(r.named)
			}
			if r.kind == "workspace" {
				p.savedRevision = r.revision
				if p.savedRevision < p.revision {
					s.saveWorkspace(nil)
				} else if p.flushNext != nil {
					next := p.flushNext
					p.flushNext = nil
					next(services)
				}
			}
			if r.kind == "named" {
				found := false
				for i, n := range p.names {
					if n.ID == r.named.ID {
						if n.Revision <= r.named.Revision {
							p.names[i] = r.named
						}
						found = true
					}
				}
				if !found {
					p.names = append(p.names, r.named)
				}
				if s.deps.AssetsChanged != nil {
					s.deps.AssetsChanged(r.named.ProfileID, r.named.ID, false)
				}
			}
			d := job.doc
			if d != nil {
				if d.closed || d.Editor == nil {
					continue
				}
				current := r.revision == d.Editor.Buffer.Version()
				if r.kind == "open" && !current {
					continue
				}
				switch r.kind {
				case "open":
					if r.path == "" {
						continue
					}
					d.Editor.Select(0, d.Editor.Buffer.Len())
					d.Editor.Insert(r.text)
					d.path, d.savedText, d.name, d.queryID = r.path, r.text, "", ""
				case "save":
					if r.path == "" {
						continue
					}
					d.path, d.savedText = r.path, r.text
					d.revision++
				case "named":
					if d.queryID != r.named.ID {
						continue
					}
					d.savedText = r.text
					d.namedRevision = max(d.namedRevision, r.named.Revision)
					d.revision++
				}
				if !current {
					continue
				}
			}
			if job.next != nil {
				job.next(services)
			}
		default:
			kept = append(kept, job)
		}
	}
	p.jobs = append(kept, p.jobs...)
}
func (s *State) GuardLeave(d *Document, next func(ui.Services)) bool {
	if s.guardGraphPropertyLeave(d, next) {
		return true
	}
	if d == nil || !d.Dirty() {
		return false
	}
	s.persistence.guardDoc, s.persistence.guardNext = d, next
	return true
}
func (s *State) GuardWorkspaceClose(next func(ui.Services)) bool {
	for _, d := range s.documents {
		if s.guardGraphPropertyLeave(d, func(services ui.Services) {
			if !s.GuardWorkspaceClose(next) && next != nil {
				next(services)
			}
		}) {
			return true
		}
	}
	if s.guardHistoryClose(next) {
		return true
	}
	if len(s.persistence.jobs) > 0 {
		s.persistence.awaitClose = next
		return true
	}
	if s.persistence.keeping {
		return false
	}
	for _, d := range s.documents {
		if !d.preview && d.Dirty() {
			s.persistence.exitOpen = true
			s.persistence.exitNext = next
			return true
		}
	}
	if p := &s.persistence; p.store != nil && !p.blocked && !p.loading && p.revision > p.savedRevision {
		s.saveWorkspace(func(services ui.Services) { p.keeping = true; next(services) })
		return true
	}
	return false
}
func (s *State) Modals(c *ui.Context) {
	s.nativeReceiptModal(c)
	s.graphPropertyModals(c)
	s.aiModal(c)
	s.historyModals(c)
	s.assetModals(c)
	s.explainModal(c)
	p := &s.persistence
	if p.guardDoc != nil {
		d := p.guardDoc
		open := true
		theme.Modal(c, &open, func() {
			ui.Column(c).Width(420).Gap(12).Children(func() {
				ui.Text(c, locales.Text("保存查询更改？"))
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, locales.Text("取消")).Clicked() {
						p.guardDoc = nil
						p.guardNext = nil
					}
					if ui.Button(c, locales.Text("保存")).Clicked() {
						next := p.guardNext
						p.guardDoc = nil
						p.guardNext = nil
						s.Save(d, false, next)
					}
					if ui.Button(c, locales.Text("放弃")).Clicked() {
						d.Editor.Select(0, d.Editor.Buffer.Len())
						d.Editor.Insert(d.savedText)
						next := p.guardNext
						p.guardDoc = nil
						p.guardNext = nil
						if next != nil {
							next(c.Services())
						}
					}
				})
			})
		})
		if !open {
			p.guardDoc = nil
			p.guardNext = nil
		}
	}
	if p.nameOpen {
		theme.Modal(c, &p.nameOpen, func() {
			ui.Column(c).Width(420).Gap(10).Children(func() {
				ui.Text(c, locales.Text("保存命名查询"))
				ui.TextInput(c, &p.name).Label(locales.Text("查询名称"))
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, locales.Text("取消")).Clicked() {
						p.nameOpen = false
						p.guardNext = nil
					}
					if ui.PrimaryButton(c, locales.Text("保存查询")).Disabled(strings.TrimSpace(p.name) == "").Clicked() {
						d := p.nameDoc
						d.name = strings.TrimSpace(p.name)
						d.queryID = queries.NewID()
						next := p.guardNext
						p.guardNext = nil
						p.nameOpen = false
						s.Save(d, false, next)
					}
				})
			})
		})
	}
	if p.exitOpen {
		theme.Modal(c, &p.exitOpen, func() {
			ui.Column(c).Width(460).Gap(12).Children(func() {
				ui.Text(c, locales.Text("退出前保存查询"))
				ui.Text(c, locales.Text("未保存文本可加密保留，重新打开后不会执行 SQL。"))
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, locales.Text("取消")).Clicked() {
						p.exitOpen = false
						p.exitNext = nil
					}
					if ui.Button(c, locales.Text("保留草稿并退出")).Disabled(p.store == nil || p.blocked || p.loading).Clicked() {
						p.exitOpen = false
						s.saveWorkspace(func(services ui.Services) {
							p.keeping = true
							if p.exitNext != nil {
								p.exitNext(services)
							}
						})
					}
					if ui.Button(c, locales.Text("逐页保存")).Clicked() {
						p.exitOpen = false
						for _, d := range s.documents {
							if d.Dirty() {
								s.GuardLeave(d, p.exitNext)
								break
							}
						}
					}
				})
			})
		})
	}
}

func (s *State) ConsumeDocuments(services ui.Services) {
	if s.persistence.closed {
		return
	}
	s.consumeHistory()
	s.consumeIO(services)
	p := &s.persistence
	if p.awaitClose != nil && s.HistoryPending() && s.history.err != "" {
		s.history.exitOpen, s.history.exitNext = true, p.awaitClose
		p.awaitClose = nil
	}
	if len(p.jobs) == 0 && !s.HistoryPending() && p.awaitClose != nil {
		next := p.awaitClose
		p.awaitClose = nil
		next(services)
	}
}

func (s *State) FlushWorkspace(w queries.Workspace, next func(ui.Services)) {
	s.ObserveWorkspace(w)
	if s.persistence.store == nil {
		if next != nil {
			next(ui.Services{})
		}
		return
	}
	if s.persistence.blocked || s.persistence.loading {
		s.report(persistenceError(queries.ErrKeyUnavailable))
		return
	}
	s.saveWorkspace(next)
}
