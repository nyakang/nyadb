package objectworkspace

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/nyakang/nyadb/internal/db/contract"
	mysqlsvc "github.com/nyakang/nyadb/internal/services/mysql"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

type mysqlTableChangeResult struct {
	profileID  int64
	generation uint64
	database   string
	table      string
	action     mysqlsvc.MySQLTableAction
	newName    string
	err        error
}

func mysqlTableActionLabel(action mysqlsvc.MySQLTableAction) string {
	switch action {
	case mysqlsvc.MySQLTableCreate:
		return "新建表"
	case mysqlsvc.MySQLTableRename:
		return "重命名"
	case mysqlsvc.MySQLTableDrop:
		return "删除表"
	case mysqlsvc.MySQLTableDeleteRows:
		return "清空表"
	case mysqlsvc.MySQLTableTruncate:
		return "截断表"
	case mysqlsvc.MySQLTableCopyStructure:
		return "仅复制表结构"
	case mysqlsvc.MySQLTableCopyData:
		return "复制表结构和数据"
	}
	return "表操作"
}

func mysqlTableActionNeedsName(action mysqlsvc.MySQLTableAction) bool {
	switch action {
	case mysqlsvc.MySQLTableCreate, mysqlsvc.MySQLTableRename,
		mysqlsvc.MySQLTableCopyStructure, mysqlsvc.MySQLTableCopyData:
		return true
	}
	return false
}

func mysqlTableActionDangerous(action mysqlsvc.MySQLTableAction) bool {
	return action == mysqlsvc.MySQLTableDrop ||
		action == mysqlsvc.MySQLTableDeleteRows ||
		action == mysqlsvc.MySQLTableTruncate
}

func (s *State) CanChangeTable(profileID int64) bool {
	return s.canAdministration(profileID) && s.runner() != nil &&
		!s.tablePending && !s.nativeTablePending() && s.session().Connected && s.session().ProfileID == profileID
}

// Shared by the native navigator and central object grid. Unsupported entries
// remain visibly disabled; they never dispatch placeholder callbacks.
func (s *State) ContextMenu(services ui.Services, m *ui.Menu, profileID int64, database, name, kind string) {
	entryScope := s.contextEntryMenu
	scope := s.contextScope(profileID, database, name, kind)
	s.contextEntryMenu = &scope
	if m.Item(locales.Text("添加到收藏夹…")).Disabled(s.deps.Favorite == nil || s.deps.CanFavorite == nil || !s.deps.CanFavorite()).Chosen() && s.contextEntryValid(entryScope, profileID, database, name) {
		s.deps.Favorite(services, profileID, database, name, kind)
	}
	if GraphDefinitionKind(kind) {
		if (kind == "图标签" || kind == "关系类型") && m.Item(locales.Text("浏览图数据（只读）")).Shortcut(0, ui.KeyEnter).Disabled(!s.canOpenQualifiedData(profileID, kind)).Chosen() && s.contextKindEntryValid(entryScope, profileID, database, name, kind) {
			s.openQualifiedData(services, profileID, database, name, kind)
		}
		if m.Item(locales.Text("查看定义（只读）")).Chosen() && s.contextKindEntryValid(entryScope, profileID, database, name, kind) {
			s.openProgram(database, name, kind)
		}
		if m.Item(locales.Text("刷新")).Shortcut(0, ui.KeyF5).Chosen() {
			s.loadObjects(services, database, true)
		}
		return
	}
	if kind == "任务" {
		if m.Item(locales.Text("查看任务")).Shortcut(0, ui.KeyEnter).Chosen() {
			s.openObjectFor(services, profileID, database, name, kind)
		}
		return
	}
	if NativeDefinitionKind(kind) {
		if m.Item(locales.Text("查看定义（只读）")).Shortcut(0, ui.KeyEnter).Chosen() {
			s.openObjectFor(services, profileID, database, name, kind)
		}
		if m.Item(locales.Text("刷新")).Shortcut(0, ui.KeyF5).Chosen() {
			s.loadObjects(services, database, true)
		}
		return
	}
	if (kind == "表" || kind == "集合") && s.deps.Namespace != nil && s.deps.OpenNativeObjects != nil {
		objectKind := "table"
		if kind == "集合" {
			objectKind = "collection"
		}
		object := s.deps.Namespace(profileID, database).Object(objectKind, name)
		for _, action := range []string{"rename_collection", "drop_collection"} {
			if s.NativeObjectManagementSupported(object, action) {
				if m.Item(locales.Text(nativeObjectActionLabel(action))).Chosen() && s.contextKindEntryValid(entryScope, profileID, database, name, kind) {
					s.deps.OpenNativeObjects(services, object, entryScope.generation, action)
				}
			}
		}
	}
	if !s.canOpenObject(profileID, kind) {
		m.Item(locales.Text("打开文档")).Disabled(true)
		if m.Item(locales.Text("刷新")).Shortcut(0, ui.KeyF5).Chosen() {
			s.loadObjects(services, database, true)
		}
		return
	}
	open, design := mysqlObjectActionLabels(kind)
	if s.deps.Engine != nil && (s.deps.Engine(profileID) == "milvus" || s.deps.Engine(profileID) == "chromadb" || s.deps.Engine(profileID) == "weaviate") && kind == "集合" {
		open, design = "打开文档", "查看定义（只读）"
	}
	if s.deps.Engine != nil && s.deps.Engine(profileID) == "victoriametrics" && kind == "指标" {
		open, design = "浏览指标样本", "查看结构（只读）"
	}
	nativeKey := kind == "键" && s.deps.Engine != nil && (s.deps.Engine(profileID) == "etcd" || s.deps.Engine(profileID) == "consul")
	if s.deps.Engine != nil && s.deps.Engine(profileID) == "solr" && (kind == "Core" || kind == "集合" || kind == "别名") {
		open, design = "打开文档", "查看 Schema（只读）"
	}
	if m.Item(locales.Text(open)).Shortcut(0, ui.KeyEnter).Chosen() && (!nativeKey || s.contextKindEntryValid(entryScope, profileID, database, name, kind)) {
		s.openObjectFor(services, profileID, database, name, kind)
	}
	if kind == "表" {
		m.Submenu(locales.Text("通过配置文件打开表"), func(sub *ui.Menu) {
			s.tableProfilesMenu(services, sub, profileID, database, name)
		}).Disabled(s.deps.TableProfiles == nil || s.deps.OpenTableProfile == nil || !s.sessionFor(profileID).Connected)
	}
	if kind == "表" && s.deps.OpenDesign != nil && s.capabilities(profileID).DesignTables {
		design = "设计表"
	}
	if m.Item(locales.Text(design)).Shortcut(ui.Ctrl, ui.KeyD).Disabled(Supports(kind)).Chosen() && (!nativeKey || s.contextKindEntryValid(entryScope, profileID, database, name, kind)) {
		if kind == "表" {
			s.openDesign(services, profileID, database, name)
		} else if s.deps.OpenStructure != nil {
			s.deps.OpenStructure(services, profileID, database, name)
		}
	}
	if kind == "表" && m.Item(locales.Text("查看结构（只读）")).Chosen() && s.deps.OpenStructure != nil {
		s.deps.OpenStructure(services, profileID, database, name)
	}
	if kind != "表" {
		viewOps, _ := s.viewBinding(profileID, database, name)
		if (kind == "视图" || kind == "view") && viewOps.Snapshot != nil {
			m.Separator()
			for _, item := range []struct{ label, action string }{{"编辑完整定义…", "alter"}, {"重命名视图…", "rename"}, {"删除对象…", "drop"}} {
				if m.Item(locales.Text(item.label)).Disabled(!s.CanView(profileID, database, name)).Chosen() && s.contextEntryValid(entryScope, profileID, database, name) {
					s.BeginView(services, profileID, database, name, item.action)
				}
			}
		}
		if (kind == "视图" || strings.EqualFold(kind, "view") || strings.EqualFold(kind, "table")) && m.Item(locales.Text("数据字典…")).Disabled(!s.CanDictionary(profileID, database, name, kind)).Chosen() && s.contextEntryValid(entryScope, profileID, database, name) {
			s.OpenDictionary(profileID, database, name, kind)
		}
		if s.deps.ObjectExecutor != nil && s.canAdministration(profileID) {
			m.Separator()
			if m.Item(locales.Text("编辑完整定义…")).Chosen() {
				s.BeginObject(services, profileID, mysqlsvc.ObjectIdentity{Database: database, Name: name, Kind: kind}, "alter")
			}
			if m.Item(locales.Text("删除对象…")).Chosen() {
				s.BeginObject(services, profileID, mysqlsvc.ObjectIdentity{Database: database, Name: name, Kind: kind}, "drop")
			}
		}
		m.Separator()
		if m.Item(locales.Text("刷新")).Shortcut(0, ui.KeyF5).Chosen() {
			s.loadObjects(services, database, true)
		}
		return
	}

	ready := s.CanChangeTable(profileID)
	begin := func(action mysqlsvc.MySQLTableAction) {
		if s.contextEntryValid(entryScope, profileID, database, name) {
			s.BeginTableChange(profileID, database, name, action)
		}
	}
	// The additional advanced Navicat functions are intentionally disabled
	// until real services and workflows exist.
	if m.Item(locales.Text("新建表")).Shortcut(ui.Ctrl, ui.KeyN).Disabled(!s.CanCreateTable(profileID, database)).Chosen() {
		begin(mysqlsvc.MySQLTableCreate)
	}
	m.Item(locales.Text("通过 AI 新建表")).Disabled(true)
	if m.Item(locales.Text("删除表")).Shortcut(0, ui.KeyDelete).Disabled(!s.CanDropTable(profileID, database, name)).Chosen() {
		begin(mysqlsvc.MySQLTableDrop)
	}
	if m.Item(locales.Text("清空表")).Disabled(!s.CanClearTable(profileID, database, name)).Chosen() {
		begin(mysqlsvc.MySQLTableDeleteRows)
	}
	if m.Item(locales.Text("截断表")).Disabled(!s.CanTruncateTable(profileID, database, name)).Chosen() {
		begin(mysqlsvc.MySQLTableTruncate)
	}
	m.Submenu(locales.Text("复制表"), func(sub *ui.Menu) {
		if sub.Item(locales.Text("结构和数据")).Chosen() {
			begin(mysqlsvc.MySQLTableCopyData)
		}
		if sub.Item(locales.Text("仅结构")).Chosen() {
			begin(mysqlsvc.MySQLTableCopyStructure)
		}
	}).Disabled(!s.CanCopyTable(profileID, database, name))
	if m.Item(locales.Text("设置权限")).Disabled(!s.CanAccounts(profileID)).Chosen() {
		s.contextEntryMenu = nil
		if s.contextEntryValid(entryScope, profileID, database, name) {
			s.OpenAccounts(services, profileID, database, name)
		}
	}
	m.Separator()
	for _, item := range []struct{ label, action string }{{"导入向导…", "import"}, {"导出向导…", "export"}, {"表配置文件", "profile"}} {
		if m.Item(locales.Text(item.label)).Disabled(s.deps.DataAction == nil || (item.action == "import" && !s.capabilities(profileID).Import)).Chosen() {
			s.deps.DataAction(services, profileID, database, name, item.action)
		}
	}
	if m.Item(locales.Text("数据字典…")).Disabled(!s.CanDictionary(profileID, database, name, kind)).Chosen() && s.contextEntryValid(entryScope, profileID, database, name) {
		s.OpenDictionary(profileID, database, name, kind)
	}
	for _, label := range []string{"数据生成…", "数据脱敏…"} {
		m.Item(locales.Text(label)).Disabled(true)
	}
	m.Separator()
	m.Submenu(locales.Text("转储 SQL 文件"), func(sub *ui.Menu) {
		for _, item := range []struct{ label, action string }{{"结构和数据…", "sql_data"}, {"仅结构…", "sql_structure"}} {
			it := item
			if sub.Item(locales.Text(it.label)).Chosen() {
				s.contextEntryMenu = nil
				if s.CanBackup(profileID) && s.contextEntryValid(entryScope, profileID, database, name) {
					s.deps.Backup(services, profileID, database, name, it.action)
				}
			}
		}
	}).Disabled(s.deps.Backup == nil || !s.CanBackup(profileID) || !s.canAdministration(profileID))
	if s.deps.BackupsFor != nil && s.deps.BackupsFor(profileID).Plan != nil && m.Item(locales.Text("备份表…")).Disabled(!s.CanBackup(profileID)).Chosen() {
		s.BeginBackup(services, profileID, database, name, "backup")
	}
	m.Submenu(locales.Text("维护"), func(sub *ui.Menu) {
		for _, item := range s.maintenanceActions(profileID, database, name) {
			it := item
			if sub.Item(locales.Text(it.Label)).Chosen() {
				s.BeginMaintenance(services, profileID, database, name, it.ID)
			}
		}
	}).Disabled(len(s.maintenanceActions(profileID, database, name)) == 0 || s.maintenance != nil || s.maintenancePanel != nil)

	for _, label := range []string{"逆向表到模型…", "创建 BI 工作区…"} {
		m.Item(locales.Text(label)).Disabled(true)
	}
	m.Separator()
	m.Submenu(locales.Text("管理组"), func(sub *ui.Menu) {
		if sub.Item(locales.Text("从组中排除")).Chosen() {
			s.AssignObjectGroup("")
		}
	})
	if m.Item(locales.Text("复制")).Shortcut(ui.Ctrl, ui.KeyC).Chosen() {
		raw, e := EncodeObjectClipboardFor(profileID, []mysqlsvc.ObjectIdentity{{Database: database, Name: name, Kind: kind}})
		if e == nil {
			services.WriteClipboard(raw)
		}
	}
	if m.Item(locales.Text("粘贴")).Shortcut(ui.Ctrl, ui.KeyV).Disabled(!ready).Chosen() {
		clip, e := DecodeObjectClipboard(services.ReadClipboard())
		if e != nil {
			s.report(e.Error())
		} else if clip.ProfileID != profileID {
			s.report("对象剪贴板属于另一连接，请显式切换到原连接")
		} else if s.deps.BatchExecutor != nil {
			s.BeginObjectBatch(profileID, clip.Objects, "copy")
		} else {
			s.report("请选择同一数据库的一张表进行复制；对象身份保留在剪贴板中")
		}
	}

	m.Item(locales.Text("共享…")).Disabled(true)
	if m.Item(locales.Text("重命名")).Shortcut(0, ui.KeyF2).Disabled(!s.CanRenameTable(profileID, database, name)).Chosen() {
		begin(mysqlsvc.MySQLTableRename)
	}
	m.Separator()
	if m.Item(locales.Text("刷新")).Shortcut(0, ui.KeyF5).
		Disabled(s.currentBrowser().Pending != "" || !s.session().Connected).Chosen() {
		s.loadObjects(services, database, true)
	}
}

func (s *State) BeginTableChange(profileID int64, database, name string, action mysqlsvc.MySQLTableAction) {
	if s.viewOp != nil {
		s.report(locales.Text("请先关闭当前视图定义窗口"))
		return
	}
	if s.nativeTablePending() {
		return
	}
	if action == mysqlsvc.MySQLTableTruncate && !s.CanChangeTable(profileID) {
		s.beginSchemaEmpty(profileID, database, name, true)
		return
	}
	if action == mysqlsvc.MySQLTableDeleteRows && !s.CanChangeTable(profileID) {
		s.beginSchemaClear(profileID, database, name)
		return
	}
	s.closeSchemaClear()
	if action == mysqlsvc.MySQLTableRename && s.canNativeRename(profileID, database, name) {
		s.beginSchemaRenameOperation(profileID, database, name)
		return
	}
	s.closeSchemaRename()
	if action != mysqlsvc.MySQLTableDrop {
		s.closeSchemaDrop()
	}
	if action != mysqlsvc.MySQLTableCopyStructure && action != mysqlsvc.MySQLTableCopyData {
		s.closeSchemaCopy()
	}
	if (action == mysqlsvc.MySQLTableCopyStructure || action == mysqlsvc.MySQLTableCopyData) && !s.CanChangeTable(profileID) {
		s.beginSchemaCopy(profileID, database, name, action == mysqlsvc.MySQLTableCopyData)
		return
	}
	if action == mysqlsvc.MySQLTableDrop && !s.CanChangeTable(profileID) {
		s.beginSchemaDrop(profileID, database, name)
		return
	}
	if action == mysqlsvc.MySQLTableCreate && !s.CanCreateTable(profileID, database) || action == mysqlsvc.MySQLTableRename && !s.CanRenameTable(profileID, database, name) || action != mysqlsvc.MySQLTableCreate && action != mysqlsvc.MySQLTableRename && !s.CanChangeTable(profileID) {
		return
	}
	s.tableDialog = true
	s.tableAction = action
	s.tableProfileID = profileID
	s.tableGeneration = s.sessionFor(profileID).Generation
	if s.deps.RuntimeGeneration != nil {
		s.tableRuntimeGeneration = s.deps.RuntimeGeneration(profileID)
	} else {
		s.tableRuntimeGeneration = 0
	}
	s.tableDatabase = database
	s.tableName = name
	s.tableNewName = ""
	if action == mysqlsvc.MySQLTableCopyStructure || action == mysqlsvc.MySQLTableCopyData {
		s.tableNewName = s.NextObjectName(profileID, name+"_copy")
	}

	if action == mysqlsvc.MySQLTableRename {
		s.tableNewName = name
	}
	s.tableConfirmation = ""
	s.tableError = ""
}

func (s *State) Modals(c *ui.Context) {
	s.databaseCreateModal(c)
	s.portableBackupModal(c)
	s.maintenanceModal(c)
	s.viewModal(c)
	s.schemaCopyModal(c)
	s.schemaDropModal(c)
	s.schemaRenameModal(c)
	s.schemaClearModal(c)
	s.dictionaryModal(c)
	s.searchModal(c)
	s.objectGroupModal(c)
	s.backupModal(c)
	s.objectManagementModal(c)
	s.accountModal(c)
	s.batchModal(c)

	if !s.tableDialog {
		return
	}
	colors := theme.Colors(c)
	label := mysqlTableActionLabel(s.tableAction)
	db, name := s.tableDatabase, s.tableName
	danger := mysqlTableActionDangerous(s.tableAction)
	theme.Modal(c, &s.tableDialog, func() {
		width, _ := c.Size()
		ui.Column(c).Width(min(float32(510), width-68)).Gap(12).Children(func() {
			ui.Text(c, locales.Text(label)).Bold().FontSize(theme.Font(c, 15))
			target := locales.Text("数据库：") + db
			if s.tableAction != mysqlsvc.MySQLTableCreate {
				target += "    " + locales.Text("表：") + name
			}
			ui.Text(c, target).
				FontSize(theme.Font(c, 12)).TextColor(colors.Muted)
			if mysqlTableActionNeedsName(s.tableAction) {
				ui.Text(c, locales.Text("目标表名称")).FontSize(theme.Font(c, 12))
				ui.TextInput(c, &s.tableNewName).Label(locales.Text("新表名称")).Grow(1)
			}
			switch s.tableAction {
			case mysqlsvc.MySQLTableCreate:
				if s.deps.NewTable != nil {
					ui.Text(c, locales.Text("输入名称后打开表设计器，预览并确认 SQL 后才会创建表。"))
				} else {
					ui.Text(c, locales.Text("创建 InnoDB 基础表，初始字段为 id BIGINT AUTO_INCREMENT PRIMARY KEY。")).FontSize(theme.Font(c, 12))
				}
			case mysqlsvc.MySQLTableDeleteRows:
				ui.Text(c, locales.Text("将执行 DELETE FROM，移除全部行；InnoDB 允许在事务中回滚，但本操作不会自动开启事务。")).FontSize(theme.Font(c, 12))
			case mysqlsvc.MySQLTableTruncate:
				ui.Text(c, locales.Text("将执行 TRUNCATE TABLE，通常重置自增值，并发生隐式提交；不能按普通删除回滚。")).FontSize(theme.Font(c, 12)).TextColor(colors.Error)
			case mysqlsvc.MySQLTableDrop:
				ui.Text(c, locales.Text("将执行 DROP TABLE，永久删除表结构和数据。可能发生隐式提交。")).FontSize(theme.Font(c, 12)).TextColor(colors.Error)
			case mysqlsvc.MySQLTableCopyData:
				ui.Text(c, locales.Text("完整公开 DDL 重建字段、约束和触发器；数据复制先于创建触发器。各步骤不是原子操作，失败后保留已完成对象。")).FontSize(theme.Font(c, 12))
			case mysqlsvc.MySQLTableRename:
				if s.canSchemaDesign(s.tableProfileID, db, name) {
					ui.Text(c, locales.Text("输入目标名称后打开表设计器，预览并确认 ALTER TABLE 后才会改名。"))
				} else {
					ui.Text(c, locales.Text("将执行 RENAME TABLE，并使原有名称下的已打开数据/结构标签失效。")).FontSize(theme.Font(c, 12))
				}
			}
			if danger {
				ui.Text(c, locales.Text("请输入原表名称以确认此操作：")).FontSize(theme.Font(c, 12))
				ui.TextInput(c, &s.tableConfirmation).Label(locales.Text("确认原表名称")).Grow(1)
			}
			if s.tableError != "" {
				ui.Text(c, s.tableError).TextColor(colors.Error).FontSize(theme.Font(c, 12))
			}
			if s.tablePending {
				ui.Text(c, locales.Text("正在执行数据库操作…")).FontSize(theme.Font(c, 12))
			}
			valid := !s.tablePending && s.tableProfileID == s.session().ProfileID &&
				s.tableGeneration == s.session().Generation && s.session().Connected
			if mysqlTableActionNeedsName(s.tableAction) {
				valid = valid && strings.TrimSpace(s.tableNewName) != "" &&
					(s.tableAction == mysqlsvc.MySQLTableCreate ||
						s.tableNewName != name)
			}
			if danger {
				valid = valid && s.tableConfirmation == name
			}
			ui.Row(c).Wrap().Justify(ui.End).Gap(8).Shrink(0).Children(func() {
				if ui.Button(c, locales.Text("取消")).Disabled(s.tablePending).Clicked() {
					s.tableDialog = false
				}
				if ui.PrimaryButton(c, locales.Text("确认"+label)).Disabled(!valid).Clicked() {
					s.startMySQLTableChange(c.Services())
				}
			})
		})
	})
}

func (s *State) startMySQLTableChange(services ui.Services) {
	if s.tablePending || !s.tableDialog || s.tableProfileID != s.session().ProfileID ||
		!s.session().Connected || s.tableGeneration != s.session().Generation {
		return
	}
	action := s.tableAction
	if mysqlTableActionDangerous(action) && s.tableConfirmation != s.tableName {
		return
	}
	if mysqlTableActionNeedsName(action) && (strings.TrimSpace(s.tableNewName) == "" ||
		(action != mysqlsvc.MySQLTableCreate && s.tableNewName == s.tableName)) {
		return
	}
	request := mysqlsvc.MySQLTableChange{
		Action: action, Database: s.tableDatabase,
		Table: s.tableName, NewName: s.tableNewName,
	}
	request.RuntimeGeneration = s.tableRuntimeGeneration
	if action == mysqlsvc.MySQLTableRename && s.canSchemaDesign(s.tableProfileID, s.tableDatabase, s.tableName) && s.deps.RenameSchema != nil {
		s.tableDialog = false
		s.deps.RenameSchema(services, s.tableProfileID, s.tableDatabase, s.tableName, s.tableNewName)
		return
	}
	if action == mysqlsvc.MySQLTableCreate {
		if s.deps.NewTable != nil {
			s.tableDialog = false
			s.deps.NewTable(services, s.tableProfileID, s.tableDatabase, s.tableNewName)
			return
		}
		// Creation has no source table. The service creates Table, while NewName
		// is the destination only for rename and copy operations.
		request.Table = s.tableNewName
		request.NewName = ""
	}
	run := s.runner()
	if run == nil {
		s.tableError = "MySQL 会话不可用"
		return
	}

	id := s.tableProfileID
	generation := s.session().Generation
	ch := make(chan mysqlTableChangeResult, 1)
	s.tableResults = ch
	s.tablePending = true
	s.tableError = ""
	ctx, cancel := context.WithCancel(context.Background())
	s.tableCancel = cancel
	complete := s.beginActivity(id, generation, request.Database, request.Table, "table", string(request.Action))
	go func() {
		err := run(ctx, id, request)
		contract.CompleteActivity(complete, managementActivityOutcome(err))
		ch <- mysqlTableChangeResult{profileID: id, generation: generation, database: request.Database,
			table: request.Table, newName: request.NewName, action: request.Action, err: err}
		services.Invalidate()
	}()
}

func (s *State) consumeMySQLTableChange(services ui.Services) {
	if s.tableResults == nil {
		return
	}
	select {
	case r := <-s.tableResults:
		if s.tableCancel != nil {
			s.tableCancel()
		}
		s.tableCancel = nil
		s.tableResults = nil
		s.tablePending = false
		current := r.profileID == s.session().ProfileID && r.generation == s.session().Generation &&
			s.session().Connected
		parked := s.sessionFor(r.profileID)
		parkedValid := parked.ProfileID == r.profileID && parked.Generation == r.generation && parked.Connected

		if !current && !parkedValid {
			s.tableDialog = false
			s.tableError = ""
			s.report("表操作的原会话已失效；执行结果可能不确定，请重新连接后检查数据库")
			return
		}
		if r.err != nil {
			s.tableDialog = current
			s.tableError = r.err.Error()
			s.report(fmt.Sprintf(locales.Text("%s失败：%v"), mysqlTableActionLabel(r.action), r.err))
		} else {
			s.tableDialog = false
			s.tableError = ""
			s.report(mysqlTableActionLabel(r.action) + "成功：" + r.database + "." + r.table)
		}
		if s.deps.Changed != nil {
			s.deps.Changed(services, TableEvent{ProfileID: r.profileID, Generation: r.generation, Database: r.database, Table: r.table, NewName: r.newName, Action: r.action, Error: r.err})
		}

	default:
	}
}

func (s *State) TableDialogOpen() bool {
	return s.tableDialog || s.schemaDrop != nil && s.schemaDrop.open && !s.schemaDrop.guarding || s.schemaCopy != nil && s.schemaCopy.open && !s.schemaCopy.guarding || s.schemaRename != nil && s.schemaRename.open && !s.schemaRename.guarding || s.schemaClear != nil && s.schemaClear.open && !s.schemaClear.guarding
}
func (s *State) TablePending() bool {
	return s.tablePending || s.nativeTablePending()
}
func (s *State) TableAction() mysqlsvc.MySQLTableAction {
	if s.schemaClear != nil {
		return mysqlsvc.MySQLTableDeleteRows
	}
	if s.schemaRename != nil {
		return mysqlsvc.MySQLTableRename
	}
	if x := s.schemaCopy; x != nil {
		if x.withData {
			return mysqlsvc.MySQLTableCopyData
		}
		return mysqlsvc.MySQLTableCopyStructure
	}
	if s.schemaDrop != nil {
		return mysqlsvc.MySQLTableDrop
	}
	return s.tableAction
}
func (s *State) TableError() string {
	if s.schemaClear != nil {
		return s.schemaClear.err
	}
	if s.schemaRename != nil {
		return s.schemaRename.err
	}
	if s.schemaCopy != nil {
		return s.schemaCopy.err
	}
	if s.schemaDrop != nil {
		return s.schemaDrop.err
	}
	return s.tableError
}

// CancelTableFor requests acknowledgement from the original operation. Keep
// pending set until its executor returns so an uncertain command cannot replay.
// Settled owned receipts survive disconnect until the user explicitly closes them.
func (s *State) CancelTableFor(profileID int64) {
	if x := s.databaseCreate; x != nil && x.profile == profileID && x.cancel != nil {
		x.cancel()
	}
	if x := s.schemaClear; x != nil && x.target.Object.ProfileID == profileID {
		if x.cancel != nil {
			x.cancel()
		}
		if !x.applying && (x.owner == nil || x.owner.last == nil) {
			s.closeSchemaClear()
		}
	}
	if x := s.schemaRename; x != nil && x.target.Object.ProfileID == profileID {
		if x.cancel != nil {
			x.cancel()
		}
		if !x.applying && (x.owner == nil || x.owner.last == nil) {
			s.closeSchemaRename()
		}
	}
	if x := s.schemaCopy; x != nil && x.target.Object.ProfileID == profileID {
		if x.cancel != nil {
			x.cancel()
		}
		if !x.applying && (x.owner == nil || x.owner.last == nil) {
			s.closeSchemaCopy()
		}
	}
	if x := s.schemaDrop; x != nil && x.target.Object.ProfileID == profileID {
		if x.cancel != nil {
			x.cancel()
		}
		if !x.applying && (x.owner == nil || x.owner.last == nil) {
			s.closeSchemaDrop()
		}
	}
	if s.tableProfileID != profileID {
		return
	}
	if s.tableCancel != nil {
		s.tableCancel()
	}
	if !s.tablePending {
		s.tableDialog = false
	}
}
