package shell

import (
	"github.com/egoist/mygo/ui"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	mysqlsvc "github.com/nyakang/nyadb/internal/services/mysql"
	"github.com/nyakang/nyadb/internal/ui/navigation"
	"github.com/nyakang/nyadb/locales"
)

// The navigation root and its settings button share the same menu.
// Navicat's unused tree background does not display a context menu.
func (s *State) profileRootMenu(m *ui.Menu) {
	if m.Item(locales.Text("新建连接…")).Chosen() {
		s.openConnectionDialog()
	}
	if m.Item(locales.Text("关闭所有连接")).Disabled(!s.sessions.HasSessions()).Chosen() {
		s.closeAllMySQLConnections()
	}
	if m.Item(locales.Text("管理连接…")).Chosen() {
		s.openConnectionManagement()
	}
	m.Separator()
	if m.Item(locales.Text("新建组")).Chosen() {
		s.navigation.BeginGroupEdit("")
	}
	m.Separator()
	if m.Item(locales.Text("刷新")).Shortcut(0, ui.KeyF5).Chosen() {
		s.loadProfiles()
	}
}

func (s *State) sidebarSettingsMenu(m *ui.Menu) {
	s.navigation.Group, s.navigation.Key = "", ""
	s.selectedProfileID = 0
	s.navigation.Row = -1
	s.objectWorkspace.SelectRow(s.sessions.Current().ProfileID, -1)
	s.sessions.SelectDatabase("")
	s.profileRootMenu(m)
}

func (s *State) profileGroupMenu(m *ui.Menu, group string) {
	s.selectGroup(group) // Right-click targets and highlights its own row.
	if m.Item(locales.Text("新建连接…")).Chosen() {
		s.selectGroup(group)
		s.openConnectionDialog()
	}
	if m.Item(locales.Text("新建组")).Chosen() {
		s.navigation.BeginGroupEdit("")
	}
	if m.Item(locales.Text("删除组")).Chosen() {
		s.navigation.GroupPendingDelete = group
		s.navigation.GroupDeleteConfirm = true
	}
	if m.Item(locales.Text("重命名")).Shortcut(0, ui.KeyF2).Chosen() {
		s.navigation.BeginGroupEdit(group)
	}
	m.Separator()
	if m.Item(locales.Text("刷新")).Shortcut(0, ui.KeyF5).Chosen() {
		s.loadProfiles()
	}
}

func (s *State) profileConnectionMenu(m *ui.Menu, name string, services ui.Services) {
	var profile connections.Profile
	found := false
	for _, p := range s.navigation.Profiles() {
		if p.Name == name {
			profile = p
			found = true
			break
		}
	}
	if !found {
		return
	}
	s.selectNavigationNode(services, navigation.ConnectionKey(profile.ID))
	canMySQL := profile.Kind.IsMySQLFamily()
	canConnect := canMySQL || profile.Kind == connections.MQTT || profile.Kind == connections.Nacos || profile.Kind == connections.InfluxDB || profile.Kind == connections.InfluxDB3 || profile.Kind == connections.VictoriaMetrics || profile.Kind == connections.ManticoreSearch || profile.Kind == connections.PrestoSQL || profile.Kind == connections.Databend || profile.Kind == connections.Access || profile.Kind == connections.Phoenix || profile.Kind == connections.Dremio || profile.Kind == connections.IRIS || profile.Kind == connections.Xugu || profile.Kind == connections.YashanDB || profile.Kind == connections.Kylin || profile.Kind == connections.DB2 || profile.Kind == connections.Firebird || profile.Kind == connections.TDengine || profile.Kind == connections.IoTDB || profile.Kind == connections.HBase || profile.Kind == connections.QuestDB || profile.Kind == connections.RQLite || profile.Kind == connections.Turso || profile.Kind == connections.H2 || profile.Kind.IsIgnite() || profile.Kind.IsHiveServer2() || profile.Kind == connections.Exasol || profile.Kind.IsPostgreSQLFamily() || profile.Kind == connections.SQLite || profile.Kind == connections.ClickHouse || profile.Kind == connections.Doris || profile.Kind == connections.SelectDB || profile.Kind == connections.StarRocks || profile.Kind == connections.Trino || profile.Kind == connections.SQLServer || profile.Kind == connections.Oracle || profile.Kind == connections.Dameng || profile.Kind == connections.DuckDB || profile.Kind.IsREST() || profile.Kind == connections.MongoDB || profile.Kind == connections.Redis || profile.Kind == connections.DynamoDB || profile.Kind == connections.Neo4j || profile.Kind == connections.NebulaGraph || profile.Kind == connections.Cassandra || profile.Kind.IsNativeKV()
	status := s.sessions.StatusFor(profile.ID)
	connected := status == "已连接"
	connecting := status == "连接中"
	connectLabel := "打开连接"
	if connected {
		connectLabel = "关闭连接"
	}
	if m.Item(locales.Text(connectLabel)).Shortcut(0, ui.KeyEnter).Disabled(!canConnect || connecting).Chosen() {
		s.selectProfileByName(name)
		if connected {
			s.disconnectMySQLSession()
		} else {
			s.startMySQLSession(services)
		}
	}
	if profile.Kind == connections.Qdrant {
		snapshots := contract.ObjectRef{ProfileID: profile.ID, Kind: "snapshot_management", Name: "snapshot_management"}
		if m.Item(locales.Text("管理快照…")).Disabled(!connected || !s.objectWorkspace.SnapshotManagementSupported(snapshots)).Chosen() {
			s.openSnapshotManagement(services, profile.ID)
		}
		target := contract.ObjectRef{ProfileID: profile.ID, Kind: "collection_management", Name: "collection_management"}
		if m.Item(locales.Text("管理集合与别名…")).Disabled(!connected || !s.objectWorkspace.CollectionManagementSupported(target)).Chosen() {
			s.openCollectionManagement(services, profile.ID)
		}
	}
	if profile.Kind == connections.Meilisearch {
		keys := contract.ObjectRef{ProfileID: profile.ID, Kind: "keys", Name: "keys"}
		if m.Item(locales.Text("管理 API 密钥…")).Disabled(!connected || !s.objectWorkspace.KeysScopeSupported(keys)).Chosen() {
			s.openKeys(services, profile.ID)
		}
		scope := ""
		if profile.MeilisearchOptions.IndexUID != "" {
			scope = profile.MeilisearchOptions.IndexUID
		}
		target := contract.ObjectRef{ProfileID: profile.ID, Catalog: scope, Kind: "tasks", Name: "tasks"}
		if m.Item(locales.Text("查看任务…")).Disabled(!connected || !s.objectWorkspace.TaskScopeSupported(target)).Chosen() {
			s.openTasks(services, profile.ID, scope)
		}
		action := "namespace_create"
		if scope != "" {
			action = "namespace_primary_key"
		}
		if m.Item(locales.Text("管理索引…")).Disabled(!connected || !s.objectWorkspace.NamespaceManagementSupported(target, action)).Chosen() {
			s.openTasks(services, profile.ID, scope)
			if t := s.currentTab(); t != nil && t.object != nil && t.object.Object() == target {
				s.objectWorkspace.OpenNamespaceManagement(t.object)
			}
		}
	}
	canSwitch := canMySQL && !connected && !connecting
	m.Submenu(locales.Text("切换连接配置文件"), func(sub *ui.Menu) {
		if sub.Item(locales.Text("默认")).Checked(profile.ActiveVariant == "").Chosen() {
			s.setProfileActiveVariant(profile.ID, "")
		}
		for _, variant := range profile.Variants {
			if sub.Item(variant.Name).Checked(profile.ActiveVariant == variant.Name).Chosen() {
				s.setProfileActiveVariant(profile.ID, variant.Name)
			}
		}
	}).Disabled(!canSwitch || len(profile.Variants) == 0)
	m.Separator()
	if m.Item(locales.Text("编辑连接")).Disabled(connecting).Chosen() {
		s.selectProfileByName(name)
		s.startEditProfile()
	}
	if m.Item(locales.Text("新建连接")).Chosen() {
		s.openConnectionDialog()
	}
	if m.Item(locales.Text("删除连接")).Shortcut(0, ui.KeyDelete).Disabled(connecting).Chosen() {
		s.selectProfileByName(name)
		s.confirmDeleteProfile()
	}
	if m.Item(locales.Text("复制连接")).Chosen() {
		s.selectProfileByName(name)
		s.duplicateProfile()
	}
	m.Separator()
	if m.Item(locales.Text("新建数据库")).Disabled(!connected || profile.Kind == connections.DynamoDB || !canMySQL && !s.objectWorkspace.CanCreateDatabase(profile.ID)).Chosen() {
		if s.objectWorkspace.CanCreateDatabase(profile.ID) {
			if s.activateObjectProfile(profile.ID) {
				s.objectWorkspace.BeginDatabaseCreate(profile.ID)
			}
		} else {
			s.objectWorkspace.BeginObject(services, profile.ID, mysqlsvc.ObjectIdentity{Database: "new_database", Kind: "database"}, "create")
		}
	}
	newRequest := "新建查询"
	if profile.Kind.IsNativeKV() {
		newRequest = "新建 KV 请求"
	}
	if m.Item(locales.Text(newRequest)).Disabled(!connected).Chosen() {
		s.selectProfileByName(name)
		if profile.Kind == connections.MQTT {
			s.OpenMQTTConsole(profile.ID)
		} else {
			s.openQuery()
		}
	}
	m.Separator()
	m.Item(locales.Text("命令列界面")).Disabled(true)
	if m.Item(locales.Text("运行 SQL 文件…")).Disabled(!canMySQL || !connected).Chosen() {
		s.openQuery()
		s.sqlWorkspace.RunFile(s.currentTab().query)
	}
	m.Submenu(locales.Text("重载"), func(sub *ui.Menu) {
		if sub.Item(locales.Text("刷新数据库对象")).Chosen() {
			s.refreshConnectionObjects(services, profile.ID)
		}
	}).Disabled(!connected)
	m.Separator()
	starLabel := "添加星标"
	if profile.Starred {
		starLabel = "移除星标"
	}
	if m.Item(locales.Text(starLabel)).Chosen() {
		s.setProfileStarred(profile.ID, !profile.Starred)
	}
	m.Submenu(locales.Text("颜色"), func(sub *ui.Menu) {
		for _, color := range connections.ProfileColors() {
			value := color
			label := value
			if label == "" {
				label = locales.Text("默认颜色")
			}
			if sub.Item(label).Checked(profile.Color == value).Chosen() {
				s.setProfileColor(profile.ID, value)
			}
		}
	})
	m.Separator()
	m.Submenu(locales.Text("管理组"), func(sub *ui.Menu) {
		if sub.Item(locales.Text("新建组")).Chosen() {
			s.navigation.BeginGroupEdit("")
		}
		sub.Submenu(locales.Text("移动到"), func(dest *ui.Menu) {
			if dest.Item(locales.Text("未分组")).Checked(profile.GroupName == "").Chosen() {
				s.moveProfileToGroup(profile.ID, "")
			}
			for _, g := range s.navigation.Groups() {
				if dest.Item(g.Name).Checked(profile.GroupName == g.Name).Chosen() {
					s.moveProfileToGroup(profile.ID, g.Name)
				}
			}
		}).Disabled(len(s.navigation.Groups()) == 0)
		if sub.Item(locales.Text("从组中排除")).Disabled(profile.GroupName == "").Chosen() {
			s.moveProfileToGroup(profile.ID, "")
		}
	})
	m.Item(locales.Text("共享…")).Disabled(true)
	m.Separator()
	if m.Item(locales.Text("刷新")).Shortcut(0, ui.KeyF5).Chosen() {
		if connected {
			s.sessions.RefreshDatabases(services.Invalidate)
		} else {
			s.loadProfiles()
		}
	}
}

func (s *State) navigationContextMenu(services ui.Services, key string, m *ui.Menu) {
	if navigation.IsGroup(key) {
		s.profileGroupMenu(m, navigation.GroupName(key))
		return
	}
	n := navigation.Parse(key)
	if n.Category == "查询" {
		opening := false
		if n.Kind == "object" {
			opening = s.sqlWorkspace.AssetContextMenu(m, n.ProfileID, n.Object, s.openNamedQuery)
		} else if n.Kind == "query_group" {
			opening = s.sqlWorkspace.AssetGroupContextMenu(m, n.ProfileID, n.GroupID)
		}
		if opening {
			s.selectNavigationNode(services, key)
		}
		return
	}
	if n.Kind == "connection" {
		for _, p := range s.navigation.Profiles() {
			if p.ID == n.ProfileID {
				s.profileConnectionMenu(m, p.Name, services)
				return
			}
		}
		return
	}
	if n.Kind != "database" && n.Kind != "category" && n.Kind != "object" {
		return
	}
	s.selectNavigationNode(services, key)
	s.navigation.Row = -1
	if n.Kind == "database" {
		if s.objectWorkspace.GraphSchemaManagementSupported(s.graphSchemaTarget(n.ProfileID, n.Database)) {
			if m.Item(locales.Text("图索引与约束管理")).Disabled(!s.canOpenGraphSchema(n.ProfileID, s.runtime.Generation(n.ProfileID), n.Database)).Chosen() {
				s.openGraphSchemaManagement(services, n.ProfileID, s.runtime.Generation(n.ProfileID), n.Database)
			}
		}
		if s.objectCapabilitiesFor(n.ProfileID).GraphExchange {
			if m.Item(locales.Text("完整图交换")).Disabled(!s.canOpenGraphExchange(n.ProfileID, s.runtime.Generation(n.ProfileID), n.Database)).Chosen() {
				s.openGraphExchange(services, n.ProfileID, n.Database, "")
			}
		}
		canManage := s.runtime.Administration(n.ProfileID) != nil && s.sessions.StatusFor(n.ProfileID) == "已连接"
		if m.Item(locales.Text("修改数据库…")).Disabled(!canManage).Chosen() {
			s.objectWorkspace.BeginObject(services, n.ProfileID, mysqlsvc.ObjectIdentity{Database: n.Database, Kind: "database"}, "alter")
		}
		if !s.objectWorkspace.NativeDatabaseManagementMenu(services, m, n.ProfileID, n.Database) && m.Item(locales.Text("删除数据库…")).Disabled(!canManage).Chosen() {
			s.objectWorkspace.BeginObject(services, n.ProfileID, mysqlsvc.ObjectIdentity{Database: n.Database, Kind: "database"}, "drop")
		}
		if m.Item(locales.Text("备份数据库…")).Disabled(!s.objectWorkspace.CanBackup(n.ProfileID)).Chosen() {
			s.objectWorkspace.BeginBackup(services, n.ProfileID, n.Database, "", "backup")
		}
		if m.Item(locales.Text("恢复备份…")).Disabled(!s.objectWorkspace.CanRestore(n.ProfileID)).Chosen() {
			s.objectWorkspace.BeginBackup(services, n.ProfileID, n.Database, "", "restore")
		}
		if m.Item(locales.Text("打开数据库")).Shortcut(0, ui.KeyEnter).
			Disabled(s.sessions.StatusFor(n.ProfileID) != "已连接").Chosen() {
			s.openMySQLDatabase(services, n.Database, false)
		}
		m.Separator()
	}
	if n.Kind == "database" || n.Kind == "category" && n.Category == "表" {
		caps := s.objectCapabilitiesFor(n.ProfileID)
		if m.Item(locales.Text("导入向导…")).Disabled(s.sessions.StatusFor(n.ProfileID) != "已连接" || !caps.Import || caps.Documents && !caps.GraphExchange || caps.GraphExchange && !s.canOpenGraphExchange(n.ProfileID, s.runtime.Generation(n.ProfileID), n.Database)).Chosen() {
			s.openDatabaseImport(n.ProfileID, n.Database)
		}
		if m.Item(locales.Text("新建表")).Shortcut(ui.Ctrl, ui.KeyN).
			Disabled(!s.objectWorkspace.CanCreateTable(n.ProfileID, n.Database)).Chosen() {
			s.objectWorkspace.BeginTableChange(n.ProfileID, n.Database, "", mysqlsvc.MySQLTableCreate)
		}
		m.Separator()
	}
	switch n.Kind {
	case "object":
		s.objectWorkspace.ContextMenu(services, m, n.ProfileID, n.Database, n.Object, n.Category)
		return
	case "category":
		if m.Item(locales.Text("显示全部对象")).Disabled(!navigation.SupportedCategory(n.Category)).Chosen() {
			s.filterMySQLObjects("全部")
		}
		m.Separator()
	}
	if m.Item(locales.Text("刷新")).Shortcut(0, ui.KeyF5).
		Disabled(s.sessions.Current().Pending != "" || s.sessions.Current().Status != "已连接").Chosen() {
		s.openMySQLDatabase(services, n.Database, true)
	}
}
