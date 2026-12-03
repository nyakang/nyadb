package shell

import (
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/dataworkspace"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) canOpenGraphExchange(profileID int64, generation uint64, database string) bool {
	w := s.sessions.Workspace(profileID)
	namespace := s.runtime.Namespace(profileID, database)
	return w != nil && w.Status == "已连接" && w.Generation == generation &&
		generation != 0 && namespace.ProfileID == profileID && namespace.Catalog != "" &&
		namespace.Catalog != "system" && namespace.Schema == "" && s.objectCapabilitiesFor(profileID).GraphExchange
}

// A database transfer tab uses qualified namespace identity, independently of
// any label/type cache. Empty databases have exactly the same entry point.
func (s *State) openGraphExchange(services ui.Services, profileID int64, database, action string) {
	w := s.sessions.Workspace(profileID)
	if w == nil || !s.canOpenGraphExchange(profileID, w.Generation, database) || !s.activateObjectProfile(profileID) {
		return
	}
	if existing := s.findDocument(tabMySQLData, profileID, database, "图交换", ""); existing != nil {
		if existing.placeholder != nil {
			s.materializeRestored(services, existing)
		}
		if existing.data != nil && action != "" {
			s.dataWorkspace.RequestAction(services, existing.data, action)
		}
		return
	}
	s.nextTabID++
	doc := s.dataWorkspace.OpenObject(s.nextTabID, s.runtime.Namespace(profileID, database).Object(contract.GraphNamespaceKind, ""), s.objectCapabilitiesFor(profileID))
	if doc == nil {
		return
	}
	s.tabs = append(s.tabs, &tab{id: s.nextTabID, kind: tabMySQLData, title: database + " · " + locales.Text("完整图交换"), data: doc})
	s.activeTab = len(s.tabs) - 1
	if action != "" {
		s.dataWorkspace.RequestAction(services, doc, action)
	}
}

// Entry points carry the original qualified metadata reference and published
// generation. A display category never substitutes for its native object kind.
func (s *State) openQualifiedData(services ui.Services, generation uint64, database string, object contract.ObjectRef) {
	w := s.sessions.Workspace(object.ProfileID)
	if w == nil || w.Status != "已连接" || w.Generation != generation ||
		object.Namespace() != s.runtime.Namespace(object.ProfileID, database) || object.Name == "" {
		return
	}
	caps := s.objectCapabilitiesFor(object.ProfileID)
	kind := ""
	switch w.Kind {
	case connections.VictoriaMetrics:
		if object.Kind != "metric" || !caps.Documents {
			return
		}
		kind = "指标"
	case connections.Milvus, connections.ChromaDB, connections.Weaviate:
		if object.Kind != "collection" || !caps.Documents {
			return
		}
		kind = "集合"
	case connections.Etcd, connections.Consul:
		if object.Kind != "keyspace" || object.Name != "keys" || !caps.KeyValues {
			return
		}
		kind = "键"
	case connections.Neo4j:
		if !caps.Documents {
			return
		}
		switch object.Kind {
		case "label":
			kind = "图标签"
		case "relationship":
			kind = "关系类型"
		default:
			return
		}
	default:
		return
	}
	found := false
	label := object.Name
	for _, item := range w.Cache[database] {
		if item.Ref == object && item.Kind == kind && (w.Kind == connections.ChromaDB || item.Name == object.Name) {
			found = true
			label = item.Name
			break
		}
	}
	if !found || !s.activateObjectProfile(object.ProfileID) {
		return
	}
	if existing := s.findDocument(tabMySQLData, object.ProfileID, database, kind, object.Name); existing != nil {
		s.dataWorkspace.Load(services, existing.data, false)
		return
	}
	s.nextTabID++
	doc := s.dataWorkspace.OpenObject(s.nextTabID, object, s.objectCapabilitiesFor(object.ProfileID))
	if doc == nil {
		return
	}
	s.tabs = append(s.tabs, &tab{id: s.nextTabID, kind: tabMySQLData, title: database + "." + label + " · " + locales.Text(kind) + " · " + locales.Text("数据"), data: doc})
	s.activeTab = len(s.tabs) - 1
	s.dataWorkspace.Load(services, doc, false)
}

func (s *State) reopenDataDocument(services ui.Services, original *dataworkspace.Document) {
	if !s.dataWorkspace.CanReopen(original) {
		return
	}
	object := original.Object()
	if object.Namespace() != s.runtime.Namespace(object.ProfileID, original.Database()) || original.Generation() != s.runtime.Generation(object.ProfileID) {
		return
	}
	for _, t := range s.tabs {
		if t.data != original {
			continue
		}
		s.dataWorkspace.Close(original)
		t.data = s.dataWorkspace.OpenObject(t.id, object, s.objectCapabilitiesFor(object.ProfileID))
		if t.data != nil {
			s.dataWorkspace.Load(services, t.data, false)
		}
		return
	}
}
