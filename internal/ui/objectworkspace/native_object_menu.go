package objectworkspace

import (
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/locales"
)

// The navigator supplies the database label; its native identity and original
// generation are captured before a menu choice can dispatch a host action.
func (s *State) NativeDatabaseManagementMenu(services ui.Services, m *ui.Menu, profile int64, database string) bool {
	if s.deps.Namespace == nil || s.deps.OpenNativeObjects == nil {
		return false
	}
	object := s.deps.Namespace(profile, database).Object("database", database)
	if !s.NativeObjectManagementSupported(object, "drop_database") {
		return false
	}
	previous := s.contextEntryMenu
	scope := s.contextScope(profile, database, database, "database")
	s.contextEntryMenu = &scope
	if m.Item(locales.Text("删除数据库…")).Chosen() && s.contextKindEntryValid(previous, profile, database, database, "database") {
		s.deps.OpenNativeObjects(services, object, previous.generation, "drop_database")
	}
	return true
}
