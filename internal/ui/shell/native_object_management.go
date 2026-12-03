package shell

import (
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/objectworkspace"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) openNativeObjectManagement(services ui.Services, object contract.ObjectRef, generation uint64, action string) {
	w := s.sessions.Workspace(object.ProfileID)
	if s.runtime == nil || generation == 0 || s.runtime.Generation(object.ProfileID) != generation || w == nil || w.Status != "已连接" || w.Generation != generation || !s.objectWorkspace.NativeObjectManagementSupported(object, action) || !s.activateObjectProfile(object.ProfileID) {
		return
	}
	for _, t := range s.tabs {
		if t.object != nil && t.object.NativeObjectManagementMode() && t.object.Object() == object {
			s.selectTab(t.id)
			return
		}
	}
	s.nextTabID++
	d := s.objectWorkspace.OpenNativeObjectManagement(s.nextTabID, object, action)
	if d == nil {
		return
	}
	s.tabs = append(s.tabs, &tab{id: s.nextTabID, kind: tabStructure, title: locales.Text("原生对象管理"), object: d})
	s.activeTab = len(s.tabs) - 1
}

func nativeObjectManagementAffects(t *tab, preview contract.ObjectManagementPreview) bool {
	o := preview.Object
	if t.profileID() != o.ProfileID {
		return false
	}
	// Native request text may reference any database or collection of this profile.
	if t.query != nil || t.kv != nil {
		return true
	}
	var ref contract.ObjectRef
	if t.data != nil {
		ref = t.data.Object()
	}
	if t.object != nil {
		ref = t.object.Object()
	}
	if ref.Namespace() != o.Namespace() {
		return false
	}
	if preview.Draft.Action == "drop_database" {
		return true
	}
	return ref.Name == o.Name || preview.Draft.Destination != "" && ref.Name == preview.Draft.Destination
}

func (s *State) guardNativeObjectManagement(services ui.Services, id, generation uint64, preview contract.ObjectManagementPreview, next func(ui.Services)) bool {
	var original *objectworkspace.Document
	for _, t := range s.tabs {
		if t.id == id {
			original = t.object
			break
		}
	}
	if original == nil || original.Object() != preview.Object || preview.Generation != generation {
		return true
	}
	sequence := s.objectWorkspace.NativeObjectManagementGuardSequence(original)
	valid := func() bool {
		return sequence != 0 && s.sessions.Current().ProfileID == preview.Object.ProfileID && s.runtime != nil && s.runtime.Generation(preview.Object.ProfileID) == generation && s.objectWorkspace.NativeObjectManagementGuardSequence(original) == sequence
	}
	if !valid() {
		return true
	}
	ids := map[uint64]bool{}
	for _, t := range s.tabs {
		if t.id != id && nativeObjectManagementAffects(t, preview) {
			ids[t.id] = true
		}
	}
	s.removeTabs(func(t *tab) bool { return valid() && ids[t.id] }, func() {
		if !valid() {
			return
		}
		// An inactive original profile cannot borrow the current profile's context.
		if s.sessions.Current().ProfileID != preview.Object.ProfileID {
			s.objectWorkspace.CancelNativeObjectManagementGuard(original)
			return
		}
		s.selectTab(id)
		next(services)
	})
	return true
}

func (s *State) nativeObjectsChanged(services ui.Services, event objectworkspace.NativeObjectManagementEvent) {
	o := event.Object
	if s.runtime == nil || event.Generation == 0 || s.runtime.Generation(o.ProfileID) != event.Generation || event.Result.Preview.Object != o || event.Result.Preview.Generation != event.Generation || !event.Result.Receipt.Submitted {
		return
	}
	database := s.sessions.NamespaceLabel(o.Namespace())
	s.sessions.InvalidateDatabaseObjects(o.ProfileID, event.Generation, database)
	if event.Result.Preview.Draft.Action == "drop_database" {
		s.sessions.RefreshNamespaces(o.ProfileID, event.Generation, services.Invalidate)
	}
}
