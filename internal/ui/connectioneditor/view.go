package connectioneditor

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

// The connection editor is a native MyGo view. Layout and tab order are based
// on observed Navicat 18 UI behavior, not on the original application's code.
func (s *State) View(c *ui.Context, width, height float32) {
	if !s.active {
		return
	}
	s.consumeSSHAgentDiscovery()
	s.consumeMySQLConnectionTest()
	s.consumeInitialSQL()
	s.consumeDriverWork()
	if s.initialSQLResults != nil {
		c.After(25 * time.Millisecond)
	}
	applyConnectionEditorFormTheme(c)

	palette := theme.Colors(c)
	w, h := max(width, float32(520)), max(height, float32(420))
	footerHeight := connectionEditorFooterHeight(c, w)
	ui.Column(c).Width(w).Height(h).Gap(0).Background(palette.Toolbar).Children(func() {
		ui.Row(c).Height(h - footerHeight).Gap(0).Children(func() {
			contentWidth := w
			if s.connectionDraft.ID != 0 && s.connectionDraft.Kind.IsMySQLFamily() &&
				s.connectionProfilesVisible {
				s.connectionConfigurationsSidebar(c, h-footerHeight)
				contentWidth -= 258
			}
			ui.Column(c).Width(contentWidth).Height(h - footerHeight).Gap(0).Children(func() {
				s.connectionEditorTabs(c)
				ui.Box(c).Height(1).Background(palette.Border)
				// Forms retain their normal metrics while small windows scroll the
				// body independently of the tabs and confirmation controls.
				formWidth := max(contentWidth, float32(520))
				ui.ScrollBoth(c).Key(s.connectionTabNames()[s.connectionEditorTab]).
					Label(locales.Text("连接设置内容")).Grow(1).FillWidth().Children(func() {
					ui.Column(c).Width(formWidth).Gap(0).AlignItems(ui.Center).Children(func() {
						s.connectionConfigurationCaption(c)
						s.connectionEditorDiagram(c)
						if s.connectionEditorTab == 0 {
							s.connectionEditorGeneral(c, formWidth)
						} else {
							s.connectionEditorOtherTab(c, formWidth)
						}
						if s.connectionError != "" {
							ui.Text(c, locales.Text(s.connectionError)).Width(connectionScaledFormWidth(c, formWidth)).FontSize(theme.Font(c, 12)).TextColor(palette.Error).Padding(15, 0)
						}
						s.connectionTestStatus(c)
					})
				})
			})
		})
		ui.Box(c).Height(1).Background(palette.Border)
		s.connectionEditorFooter(c, w)
	})
	s.mysqlInitialQueryModal(c)
	s.prestoSQLRemoveModal(c)
	s.reconcileSSHAgentDiscovery()
	if s.sshAgentDiscovery.results != nil || s.driverWork.results != nil {
		c.After(25 * time.Millisecond)
	}
}

func connectionEditorTabNames(kind connections.Kind) []string {
	switch kind {
	case connections.PrestoSQL, connections.Databend, connections.ZooKeeper:
		return []string{"常规", "高级", "SSL", "备注"}
	case connections.TDengine, connections.IoTDB, connections.HBase, connections.QuestDB, connections.RQLite, connections.Turso, connections.Consul, connections.Etcd, connections.Neo4j, connections.VictoriaMetrics, connections.InfluxDB, connections.InfluxDB3, connections.Milvus, connections.Weaviate, connections.ChromaDB, connections.Qdrant, connections.Meilisearch, connections.DynamoDB:
		return []string{"常规", "高级", "SSL", "备注"}
	case connections.Access, connections.DB2, connections.Phoenix, connections.Dremio, connections.IRIS, connections.Xugu, connections.YashanDB, connections.Oscar, connections.Vastbase, connections.GBase8a, connections.GBase8s, connections.GBase8c, connections.HighGo, connections.UXDB, connections.Cache, connections.Vertica, connections.Kylin, connections.Firebird, connections.ManticoreSearch, connections.DuckDB, connections.H2:
		return []string{"常规", "高级", "备注"}
	case connections.Ignite, connections.Ignite3, connections.Hive, connections.Spark, connections.Kyuubi, connections.Impala, connections.NebulaGraph, connections.Exasol:
		return []string{"常规", "SSL", "备注"}
	case connections.SQLite:
		return []string{"常规", "高级", "附加的数据库", "HTTP", "备注"}
	case connections.Cloudberry, connections.OpenTenBase, connections.CockroachDB, connections.KWDB, connections.OpenGauss, connections.GaussDB, connections.Kingbase:
		return []string{"常规", "高级", "SSL", "备注"}
	case connections.PostgreSQL:
		return []string{"常规", "高级", "SSL", "SSH", "HTTP", "备注"}
	case connections.Redis, connections.SQLServer, connections.Oracle, connections.MongoDB, connections.Dameng, connections.SelectDB:
		return []string{"常规", "高级", "SSL", "备注"}
	case connections.CouchDB, connections.Cassandra, connections.Solr, connections.Easysearch, connections.Elasticsearch, connections.Trino, connections.StarRocks, connections.Doris, connections.ClickHouse, connections.MQTT, connections.Nacos:
		return []string{"常规", "SSL", "备注"}
	default:
		return []string{"常规", "高级", "数据库", "SSL", "SSH", "HTTP", "备注"}
	}
}

func (s *State) connectionTabNames() []string {
	if s.connectionDraft.Kind == connections.Trino && s.connectionDraft.TrinoOptions.Mode == "jdbc" {
		return []string{"常规", "高级", "SSL", "备注"}
	}
	if s.connectionDraft.Kind.IsMySQLFamily() && s.mysqlCompatibilityVisible {
		return []string{"常规", "高级", "数据库", "SSL", "SSH", "HTTP", "兼容性", "备注"}
	}
	return connectionEditorTabNames(s.connectionDraft.Kind)
}

func (s *State) connectionEditorTabs(c *ui.Context) {
	palette := theme.Colors(c)

	names := s.connectionTabNames()
	if s.connectionEditorTab >= len(names) {
		s.connectionEditorTab = 0
	}
	ui.ScrollHorizontal(c).Height(theme.RowHeight(c, 29)).FillWidth().Gap(0).Background(palette.Toolbar).Children(func() {
		tabs := ui.TabsBase(c, &s.connectionEditorTab, len(names))
		tabs.List.Gap(0).Children(func() {
			for i, name := range names {
				item := tabs.Tab(i).Height(theme.RowHeight(c, 28)).Padding(4, 12).Border(1, palette.Border)
				if i == s.connectionEditorTab {
					item.Background(palette.Selection).TextColor(palette.SelectionText)
				}
				item.Children(func() {
					ui.Text(c, locales.Text(name)).FontSize(theme.Font(c, 12)).SingleLine()
				})
			}
		})
	})
}

func (s *State) connectionEditorDiagram(c *ui.Context) {
	palette := theme.Colors(c)

	// The tunnel endpoint appears across tabs, mirroring the original
	// connection editor; all graphics are independently authored for NyaDB.
	if s.connectionDraft.Kind.IsMySQLFamily() &&
		s.connectionDraft.MySQLAdvanced.HTTP.Enabled {
		ui.Row(c).MinHeight(91).Gap(7).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Column(c).MinWidth(theme.Font(c, 65)).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
				theme.Icon(c, "connection", 36, palette.Muted)
				ui.Text(c, "NyaDB").FontSize(theme.Font(c, 11)).SingleLine()
			})
			ui.Box(c).Width(75).Height(2).Background(palette.Border)
			ui.Column(c).MinWidth(theme.Font(c, 65)).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
				theme.Icon(c, "ssh-server", 36, palette.Muted)
				ui.Text(c, locales.Text("HTTP 服务器")).FontSize(theme.Font(c, 11)).SingleLine()
			})
			ui.Box(c).Width(75).Height(2).Background(palette.Border)
			ui.Column(c).MinWidth(theme.Font(c, 65)).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
				theme.Icon(c, "database", 36, palette.Muted)
				ui.Text(c, locales.Text("数据库")).FontSize(theme.Font(c, 11)).SingleLine()
			})
		})
		return
	}
	// The original inserts an SSH server node only when the tunnel is
	// enabled. These icons are independently authored NyaDB assets.
	if s.connectionDraft.Kind.IsMySQLFamily() &&
		s.connectionDraft.MySQLAdvanced.SSH.Enabled {
		ui.Row(c).MinHeight(91).Gap(7).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Column(c).MinWidth(theme.Font(c, 65)).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
				theme.Icon(c, "connection", 36, palette.Muted)
				ui.Text(c, "NyaDB").FontSize(theme.Font(c, 11)).SingleLine()
			})
			ui.Box(c).Width(75).Height(2).Background(palette.Border)
			ui.Column(c).MinWidth(theme.Font(c, 65)).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
				theme.Icon(c, "ssh-server", 36, palette.Muted)
				ui.Text(c, locales.Text("SSH 服务器")).FontSize(theme.Font(c, 11)).SingleLine()
			})
			ui.Box(c).Width(75).Height(2).Background(palette.Border)
			ui.Column(c).MinWidth(theme.Font(c, 65)).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
				theme.Icon(c, "database", 36, palette.Muted)
				ui.Text(c, locales.Text("数据库")).FontSize(theme.Font(c, 11)).SingleLine()
			})
		})
		return
	}
	ui.Row(c).MinHeight(91).Gap(8).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ui.Column(c).MinWidth(theme.Font(c, 42)).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
			theme.Icon(c, "connection", 37, palette.Muted)
			ui.Text(c, "NyaDB").FontSize(theme.Font(c, 11)).SingleLine()
		})
		ui.Box(c).Width(112).Height(2).Background(palette.Border)
		ui.Column(c).MinWidth(theme.Font(c, 42)).Shrink(0).Gap(3).AlignItems(ui.Center).Children(func() {
			theme.Icon(c, "database", 37, palette.Muted)
			ui.Text(c, locales.Text("数据库")).FontSize(theme.Font(c, 11)).SingleLine()
		})
	})
}

func (s *State) connectionEditorGeneral(c *ui.Context, width float32) {
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth := connectionFormLabelWidth
	fieldWidth := formWidth - labelWidth
	p := &s.connectionDraft
	theme.Form(c, formWidth, func() {
		s.editorInputRow(c, "连接名称：", "连接名称", &p.Name, labelWidth, fieldWidth)
		ui.Box(c).Height(theme.RowHeight(c, 31))
		if p.Kind == connections.SQLite {
			s.editorSQLiteFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Access {
			s.editorAccessFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.DuckDB {
			s.editorDuckDBFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.H2 {
			s.editorH2Fields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.DynamoDB {
			s.editorDynamoDBFields(c, labelWidth, fieldWidth)
			return
		}
		s.editorInputRow(c, "主机：", "主机", &p.Host, labelWidth, fieldWidth)
		s.editorInputRow(c, "端口：", "端口", &s.connectionPort, labelWidth, min(fieldWidth, float32(80)))
		if p.Kind == connections.MQTT {
			s.editorMQTTFields(c, labelWidth, fieldWidth)
		}
		if p.Kind == connections.RQLite {
			s.editorRQLiteFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Consul {
			s.editorConsulFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.PrestoSQL {
			s.editorPrestoSQLFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.DB2 {
			s.editorDB2Fields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Phoenix {
			s.editorPhoenixFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Dremio {
			s.editorDremioFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind.IsSchemaAgent() {
			s.editorSchemaAgentFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Kylin {
			s.editorKylinFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.IRIS {
			s.editorIRISFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Firebird {
			s.editorFirebirdFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Databend {
			s.editorDatabendFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.ZooKeeper {
			s.editorZooKeeperFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Etcd {
			s.editorEtcdFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Neo4j {
			s.editorNeo4jFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.VictoriaMetrics {
			s.editorVictoriaMetricsFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.InfluxDB {
			s.editorInfluxDBFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.InfluxDB3 {
			s.editorInfluxDB3Fields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Milvus {
			s.editorMilvusFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Weaviate {
			s.editorWeaviateFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.ChromaDB {
			s.editorChromaFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Qdrant {
			s.editorQdrantFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Meilisearch {
			s.editorMeilisearchFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.CouchDB {
			s.editorCouchDBFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Cassandra {
			s.editorCassandraFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Solr {
			s.editorSolrFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Easysearch {
			s.editorEasysearchFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Elasticsearch {
			s.editorElasticsearchFields(c, labelWidth, fieldWidth)
			return
		}
		if p.Kind == connections.Trino {
			s.trinoDriverFields(c, fieldWidth)
			s.editorInputRow(c, "默认 Catalog：", "Trino 默认 Catalog", &p.Database, labelWidth, fieldWidth)
			s.editorInputRow(c, "默认 Schema：", "Trino 默认 Schema", &p.TrinoOptions.DefaultSchema, labelWidth, fieldWidth)
		}
		if p.Kind.IsIgnite() || p.Kind.IsHiveServer2() || p.Kind == connections.NebulaGraph || p.Kind == connections.Exasol || p.Kind.IsPostgreSQLFamily() || p.Kind == connections.ClickHouse || p.Kind == connections.Doris || p.Kind == connections.SelectDB || p.Kind == connections.StarRocks || p.Kind == connections.SQLServer || p.Kind == connections.MongoDB || p.Kind == connections.Redis || p.Kind == connections.Dameng {
			s.editorInputRow(c, "初始数据库：", "初始数据库", &p.Database, labelWidth, fieldWidth)
		}
		if p.Kind == connections.Oracle {
			theme.Field(c, locales.Text("连接类型："), func() {
				connectionFormSelect(c, &p.OracleOptions.ConnectionType, []string{"service", "sid"}, "Oracle 连接类型", fieldWidth, false)
			})
			s.editorInputRow(c, "服务名 / SID：", "服务名 / SID", &p.Database, labelWidth, fieldWidth)
		}
		s.editorInputRow(c, "用户名：", "用户名", &p.Username, labelWidth, min(fieldWidth, float32(200)))
		if p.Kind == connections.Impala {
			ui.Text(c, "NOSASL").TextColor(theme.Colors(c).Muted)
			return
		}
		theme.Field(c, locales.Text("密码："), func() {

			s.formTextInput(c, &s.connectionSecret, "密码", min(fieldWidth, float32(200)), false, true)
		})
		ui.Row(c).Height(theme.RowHeight(c, 28)).Gap(0).AlignItems(ui.Center).Children(func() {
			connectionFormCheckbox(c, &s.connectionSavePassword, "保存密码",
				s.connectionDraft.Kind == connections.SQLite || s.credentialVault == nil)
		})
		if p.Kind == connections.OceanBase {
			ui.Text(c, locales.Text("仅支持 MySQL 租户；用户名使用 user@tenant。")).TextColor(theme.Colors(c).Muted)
		}
	})
}

func (s *State) editorInputRow(
	c *ui.Context, caption, label string, target *string, labelWidth, fieldWidth float32,
) {
	s.formField(c, caption, label, func() {

		input := s.formTextInput(c, target, label, fieldWidth,
			s.connectionDraft.ID != 0 && s.connectionActiveConfig != 0 && label == "连接名称", false)
		if label == "连接名称" && s.connectionActiveConfig == 0 && s.connectionNameFocusPending {
			// Focus just once when the editor opens. Continuous AutoFocus on
			// rerender steals keyboard focus from the configuration sidebar.
			input.AutoFocus()
			s.connectionNameFocusPending = false
		}
	})
}

func (s *State) editorSQLiteFields(c *ui.Context, labelWidth, fieldWidth float32) {
	palette := theme.Colors(c)

	ui.Row(c).Height(theme.RowHeight(c, 27)).Gap(0).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(labelWidth)
		connectionFormCheckbox(c, &s.connectionDraft.SQLiteOptions.RequireExisting, "现有数据库文件", s.connectionDraft.SQLiteOptions.ReadOnly)
	})
	theme.Field(c, locales.Text("数据库文件："), func() {
		ui.Row(c).Gap(0).FillWidth().AlignItems(ui.Center).Children(func() {

			s.formTextInput(c, &s.connectionDraft.Database, "数据库文件", fieldWidth-connectionFormBrowseGap-connectionFormBrowseSize, false, false)
			ui.Box(c).Width(connectionFormBrowseGap)
			connectionFormBrowse(c, "浏览文件", s.sqliteFilePicker == nil, s.sqliteFilePicker)
		})
	})
	ui.Row(c).Gap(0).Children(func() {
		ui.Box(c).Width(labelWidth)
		ui.Text(c, locales.Text("在高级页设置只读、文件创建和锁等待；附加库需使用现有文件。")).
			FontSize(theme.Font(c, 11)).TextColor(palette.Muted)
	})
}

func (s *State) connectionEditorOtherTab(c *ui.Context, width float32) {
	palette := theme.Colors(c)

	names := s.connectionTabNames()
	tab := names[s.connectionEditorTab]
	if tab == "备注" {
		s.connectionNotesEditor(c, width)
		return
	}
	if !s.connectionDraft.Kind.IsMySQLFamily() && s.connectionEngineOptions(c, width, tab) {
		return
	}
	formWidth := connectionScaledFormWidth(c, width)
	labelWidth := connectionFormLabelWidth
	if s.connectionDraft.Kind.IsMySQLFamily() {
		switch tab {
		case "高级":
			s.connectionMySQLAdvanced(c, width)
			return
		case "兼容性":
			s.connectionMySQLCompatibility(c, width)
			return
		case "数据库":
			_, height := c.Size()
			s.connectionMySQLDatabases(c, width, height)
			return
		case "SSL":
			s.connectionMySQLSSL(c, width)
			return
		case "SSH":
			s.connectionMySQLSSH(c, width)
			return
		case "HTTP":
			s.connectionMySQLHTTP(c, width)
			return
		}
	}
	theme.Form(c, formWidth, func() {
		// The profile model already has a database field. Keeping it on MySQL's
		// database tab avoids adding a field not present on its observed General tab.
		if tab == "数据库" {
			s.editorInputRow(c, "默认数据库：", "默认数据库", &s.connectionDraft.Database,
				labelWidth, formWidth-labelWidth)
			ui.Text(c, locales.Text("数据库筛选与连接后数据库列表将在驱动接入后实现。")).
				FontSize(theme.Font(c, 11)).TextColor(palette.Muted)
			return
		}
		ui.Text(c, locales.Text(tab)+" · "+locales.Text("配置尚未实现")).FontSize(theme.Font(c, 13)).TextColor(palette.Muted)
		ui.Text(c, locales.Text("此页仅保留原版导航位置；相关设置不会被静默保存或应用。")).
			FontSize(theme.Font(c, 11)).TextColor(palette.Muted)
	})
}

func connectionEditorFooterHeight(c *ui.Context, width float32) float32 {
	if width < theme.Font(c, 497)+53 {
		return 2*theme.RowHeight(c, connectionFooterControlHeight) + 24
	}
	return theme.RowHeight(c, 43)
}

func (s *State) connectionEditorFooter(c *ui.Context, width float32) {
	palette := theme.Colors(c)

	ui.Row(c).Wrap().Height(connectionEditorFooterHeight(c, width)-1).Padding(5, 9).Gap(7).AlignItems(ui.Center).
		Background(palette.Toolbar).Children(func() {
		// Show/hide the native editing configuration sidebar.
		if theme.IconButton(c, "", "sidebar").Width(theme.Font(c, 26)).Height(theme.RowHeight(c, connectionFooterControlHeight)).
			Background(palette.Header).Border(1, palette.Border).
			Disabled(s.connectionDraft.ID == 0 || !s.connectionDraft.Kind.IsMySQLFamily()).
			Label(locales.Text("切换连接配置文件侧栏")).Clicked() {
			s.connectionProfilesVisible = !s.connectionProfilesVisible
		}
		if ui.Button(c, "URI").Width(theme.Font(c, 76)).Height(theme.RowHeight(c, connectionFooterControlHeight)).
			Background(palette.Header).Border(1, palette.Border).
			Label(locales.Text("通过 URI 配置连接")).Clicked() {
			s.BeginURIFromEditor()
		}
		if s.connectionTesting {
			if ui.Button(c, locales.Text("取消测试")).Width(theme.Font(c, 155)).Height(theme.RowHeight(c, connectionFooterControlHeight)).Background(palette.Header).Border(1, palette.Border).Clicked() {
				s.cancelMySQLConnectionTest()
				s.connectionTestMessage = locales.Text("连接测试已取消")
			}
		} else if ui.Button(c, locales.Text("测试连接")).Width(theme.Font(c, 155)).Height(theme.RowHeight(c, connectionFooterControlHeight)).
			Background(palette.Header).Border(1, palette.Border).
			Disabled(!s.connectionDraft.Kind.IsMySQLFamily() && s.connectionTester == nil).Label(s.connectionTestLabel()).Clicked() {
			s.startMySQLConnectionTest(c.Services())
		}
		ui.Box(c).Grow(1)
		if s.connectionDraft.ID == 0 {
			if ui.Button(c, locales.Text("上一步")).Width(theme.Font(c, 80)).Height(theme.RowHeight(c, connectionFooterControlHeight)).
				Background(palette.Header).Border(1, palette.Border).
				Disabled(s.connectionDraft.ID != 0).Clicked() {
				s.Back()
			}
		}
		if ui.Button(c, locales.Text("确定")).Width(theme.Font(c, 80)).Height(theme.RowHeight(c, connectionFooterControlHeight)).
			Background(palette.Header).Border(1, palette.Border).Label(locales.Text("保存连接")).Clicked() {
			s.Save()
		}
		if ui.Button(c, locales.Text("取消")).Width(theme.Font(c, 80)).Height(theme.RowHeight(c, connectionFooterControlHeight)).
			Background(palette.Header).Border(1, palette.Border).
			Label(locales.Text("取消连接向导")).Clicked() {
			s.Cancel()
		}
	})
}

// connectionNotesEditor reproduces the full-width multiline Notes page.
// The draft is persisted only when the connection editor's Confirm action
// succeeds; Cancel discards it along with the other draft changes.
func (s *State) connectionNotesEditor(c *ui.Context, width float32) {
	palette := theme.Colors(c)

	_, height := c.Size()
	formWidth := max(float32(480), width-40)
	editorHeight := max(float32(180), min(float32(475), height-226))
	ui.Column(c).Width(formWidth).Gap(4).Children(func() {
		ui.Row(c).Height(theme.RowHeight(c, 22)).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.Text("颜色"))
			ui.Select(c, &s.connectionDraft.Color, connections.ProfileColors()).Label(locales.Text("连接颜色")).Width(120)
			ui.Text(c, locales.Text("备注：*")).FontSize(theme.Font(c, 12))
		})
		notes := ui.TextArea(c, &s.connectionDraft.Notes).
			Label(locales.Text("连接备注")).
			Width(formWidth).Height(editorHeight).
			Padding(7, 6).FontSize(theme.Font(c, 12)).
			Background(palette.App).Border(1, palette.App)
		theme.BindNativeEdit(c, notes, "connection/notes", s.editFocus, s.editTarget, func() bool { return s.active && !s.uriOpen }, true, false)
		ui.Row(c).Height(18).AlignItems(ui.Center).Children(func() {
			ui.Text(c, locales.Text("* 更改将应用于所有连接配置文件。")).
				FontSize(theme.Font(c, 11)).TextColor(palette.Muted)
		})
	})
}

func (s *State) connectionTestLabel() string {
	if s.connectionDraft.Kind == connections.MySQL {
		return locales.Text("测试当前 MySQL 配置")
	}
	if s.connectionDraft.Kind.IsMySQLFamily() {
		return fmt.Sprintf(locales.Text("测试当前 %s 配置"), connectionKindName(s.connectionDraft.Kind))
	}
	return locales.Text("测试连接")
}
