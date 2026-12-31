// Package bootstrap wires the native MyGo desktop application.
package bootstrap

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/assets/appicon"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/aisql"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/credentials"
	"github.com/nyakang/nyadb/internal/services/datasources"
	"github.com/nyakang/nyadb/internal/services/favorites"
	"github.com/nyakang/nyadb/internal/services/queries"
	"github.com/nyakang/nyadb/internal/services/snapshotfiles"
	"github.com/nyakang/nyadb/internal/storage/localdb"
	"github.com/nyakang/nyadb/internal/ui/kvworkspace"
	"github.com/nyakang/nyadb/internal/ui/objectworkspace"
	"github.com/nyakang/nyadb/internal/ui/shell"
	"github.com/nyakang/nyadb/internal/ui/sqlworkspace"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

// Run starts the main OS-thread event loop; call it from main.
func Run() error {
	// Keep Windows 11's native HMENU interaction but use a denser layout,
	// matching the compact menus already configured for Linux GTK.
	// This must be configured before App.Run initializes the backend.
	mygo.App.SetMenuDensity(mygo.MenuCompact)
	configDir, err := os.UserConfigDir()
	if err != nil {
		return fmt.Errorf("resolve NyaDB configuration directory: %w", err)
	}
	db, err := localdb.Open(filepath.Join(configDir, "NyaDB", "config.sqlite"))
	if err != nil {
		return fmt.Errorf("open NyaDB profile database: %w", err)
	}
	defer db.Close()
	if err := loadAppearance(db); err != nil {
		return err
	}
	state := shell.NewWithProfiles(connections.NewService(localdb.NewProfileStore(db)))
	state.SetDriverPackages(managedDriverPackages())
	snapshotStore, snapshotErr := newKVSnapshotStore("")
	if snapshotErr != nil {
		fmt.Fprintf(os.Stderr, "NyaDB Snapshot storage unavailable: %v\n", snapshotErr)
	}
	defer func() {
		state.CloseMySQLSessions()
		if err := snapshotStore.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "NyaDB Snapshot storage cleanup: %v\n", err)
		}
	}()
	state.SetAISQL(aisql.NewStore(localdb.NewAISQLRepository(db), credentials.AISQLKeys{}), aisql.Client{})
	state.SetFavoritesStore(favorites.NewStore(localdb.NewFavoritesRepository(db)))
	state.SetCredentialVault(credentials.NewOSVault())
	hosts, err := credentials.DefaultHostStore()
	if err != nil {
		return fmt.Errorf("resolve SSH host trust storage: %w", err)
	}
	state.EnableTunnelServices(credentials.NewTunnelStore(true), hosts)
	state.SetDataSources(datasources.Open, datasources.Capabilities)
	state.SetDataLayoutPreferences(
		func(key string) (string, error) { return localdb.Preference(db, key) },
		func(key, value string) error { return localdb.SetPreference(db, key, value) },
	)
	// Research-only, opt-in runtime PNGs. The files remain outside resources/
	// and are never embedded in the application or its distribution packages.
	if os.Getenv("NYADB_RESEARCH_ICONS") == "1" {
		dir := os.Getenv("NYADB_RESEARCH_ICON_DIR")
		if dir == "" {
			dir = filepath.Join("temp", "research", "navicat-png-inventory", "named")
		}
		count, loadErr := state.LoadLocalResearchIcons(dir)
		fmt.Fprintf(os.Stderr, "NyaDB research icon mode: loaded %d icons\n", count)
		if loadErr != nil {
			fmt.Fprintf(os.Stderr, "NyaDB research icon warning: %v\n", loadErr)
		}
	}
	queryStore := queries.NewStore(localdb.NewSQLRepository(db), credentials.WorkspaceKey{})
	state.SetInitialSQLStore(queryStore)
	state.EnableAutoConnect()
	mygo.App.WhenReady(func() {
		if err := mygo.App.Dock.SetIcon(appicon.PNG()); err != nil {
			fmt.Fprintf(os.Stderr, "NyaDB application icon: %v\n", err)
		}
		setNativeAppearance(theme.CurrentMode())
		window := mygo.NewWindow(mygo.WindowOptions{
			Title:     "NyaDB",
			Width:     1280,
			Height:    800,
			MinWidth:  840,
			MinHeight: 560,
			StateKey:  "main",
			Content:   ui.View(state.View),
		})
		var chooser *mygo.Window
		state.SetEditMenuHost(func(entries []theme.EditMenuEntry) {
			parent := window
			if chooser != nil {
				parent = chooser
			}
			parent.Update(func() {
				items := make([]*mygo.MenuItem, 0, len(entries))
				roles := map[string]mygo.MenuRole{"undo": mygo.RoleUndo, "redo": mygo.RoleRedo, "cut": mygo.RoleCut, "copy": mygo.RoleCopy, "paste": mygo.RolePaste, "select_all": mygo.RoleSelectAll}
				for _, entry := range entries {
					item := &mygo.MenuItem{Label: entry.Label, Disabled: !entry.Enabled}
					if entry.Native {
						item.Role = roles[entry.Command]
					} else {
						run := entry.Run
						item.Click = func(*mygo.MenuItem, *mygo.Window) { run() }
					}
					items = append(items, item)
				}
				mygo.NewMenu(items).Popup(parent)
			})
		})
		state.SetSQLPersistence(queryStore, sqlworkspace.Files{
			OpenPath: func() (string, error) {
				paths, e := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: window, Title: locales.Text("打开 SQL 文件"), Filters: []mygo.FileFilter{{Name: "SQL", Extensions: []string{"sql", "cql", "cypher", "cyp"}}}})
				if e != nil || len(paths) == 0 {
					return "", e
				}
				return paths[0], nil
			},
			SavePath: func(name string) (string, error) {
				return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: window, Title: locales.Text("保存 SQL 文件"), DefaultPath: name})
			},
			OpenReader: func(path string) (io.ReadCloser, error) { return os.Open(path) },
			Read:       queries.ReadFile, Write: queries.WriteFile, WriteStream: queries.WriteStream,
		}, func() { window.Update(func() {}) })

		state.SetKVFiles(kvworkspace.Files{
			OpenPath: func() (string, error) {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: window, Title: locales.Text("打开 KV 请求文件"), Filters: []mygo.FileFilter{{Name: "KV", Extensions: []string{"nyakv"}}}})
				if err != nil || len(paths) == 0 {
					return "", err
				}
				return paths[0], nil
			},
			SavePath: func(name string) (string, error) {
				return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: window, Title: locales.Text("保存 KV 文件"), DefaultPath: name})
			},
			OpenReader:  func(path string) (io.ReadCloser, error) { return os.Open(path) },
			WriteStream: queries.WriteStream,
		})

		if snapshotStore != nil {
			state.SetKVSnapshotOperations(snapshotStore.store, kvworkspace.SnapshotFiles{
				Operations: snapshotStore.store,
				SavePath: func(kind contract.KVSnapshotFileKind, name string) (string, error) {
					return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: window, Title: locales.Text("选择原 Snapshot 保存目标"), DefaultPath: name})
				},
			})
		}
		state.SetBackupFiles(objectworkspace.BackupFiles{
			Open: func() (string, error) {
				paths, e := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: window, Title: locales.Text("恢复 NyaDB 备份"), Filters: []mygo.FileFilter{{Name: "Database Backup", Extensions: []string{"nyabackup", "dump", "sqlite", "db"}}}})
				if e != nil || len(paths) == 0 {
					return "", e
				}
				return paths[0], nil
			},
			Save: func(name string) (string, error) {
				return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: window, Title: locales.Text("保存备份"), DefaultPath: name})
			}, Write: queries.WriteStream,
		})
		state.SetSnapshotFiles(objectworkspace.SnapshotFiles{
			Open: func() (string, error) {
				paths, e := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: window, Title: locales.Text("选择源归档"), Filters: []mygo.FileFilter{{Name: "Qdrant Snapshot", Extensions: []string{"snapshot"}}}})
				if e != nil || len(paths) == 0 {
					return "", e
				}
				return paths[0], nil
			},
			Save: func(name string) (string, error) {
				return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: window, Title: locales.Text("选择下载目标"), DefaultPath: name})
			},
			Operations: snapshotfiles.Operations(),
		})
		state.SetEngineFiles(func(name string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: window, DefaultPath: name})
		}, queries.WriteStream)
		state.SetMQTTFiles(func(name string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: window, Title: "导出 MQTT 消息历史", DefaultPath: name})
		}, queries.WriteStream)
		state.SetDictionaryFilePicker(func(name string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: window, Title: locales.Text("导出数据字典"), DefaultPath: name})
		})
		window.OnClose(func(e *mygo.CloseEvent) {
			if state.RequestWorkbenchClose(func() { window.Close() }) {
				e.PreventDefault()
				window.Update(func() {})
			}
		})
		window.OnClosed(func() { state.CloseMySQLSessions() })
		// Native parent-owned modal window, not an in-workspace overlay.
		// The OS provides the title bar, window movement and close button.
		refreshWindows := func() {
			window.Update(func() {})
			if chooser != nil {
				chooser.Update(func() {})
			}
		}
		state.SetThemePreferenceSaver(func(key, value string) error {
			err := localdb.SetPreference(db, key, value)
			if err != nil {
				fmt.Fprintf(os.Stderr, "NyaDB appearance preference: %v\n", err)
			}
			return err
		})
		state.SetAppearanceHandler(func(mode theme.Mode) {
			setNativeAppearance(mode)
			refreshWindows()
		})
		state.SetColorSchemeHandler(func(theme.Scheme) { refreshWindows() })
		state.SetMetricsHandler(func(theme.MetricsPreferences) { refreshWindows() })
		mygo.Theme.OnUpdated(func() {
			applyNativeGTKTheme(theme.CurrentMode())
			refreshWindows()
		})
		updateChooserIcon := func() {
			if chooser == nil {
				return
			}
			icon, err := state.ConnectionWindowIcon()
			if err == nil {
				err = chooser.SetIcon(icon)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "NyaDB connection icon: %v\n", err)
			}
		}
		mygo.App.OnLocaleChanged(func(string) {
			if chooser != nil {
				chooser.SetTitle(state.ConnectionWindowTitle())
			}
		})
		state.SetConnectionWindowHost(func() {
			if chooser != nil {
				chooser.Focus()
				return
			}
			chooserWidth, chooserHeight := state.ConnectionWindowSize()
			chooser = mygo.NewWindow(mygo.WindowOptions{
				Title:          state.ConnectionWindowTitle(),
				Parent:         window,
				Modal:          true,
				Width:          chooserWidth,
				Height:         chooserHeight,
				MinWidth:       720,
				MinHeight:      520,
				SkipTaskbar:    true,
				UseContentSize: true,
				Content:        ui.View(state.ConnectionWindowView),
			})
			updateChooserIcon()
			chooser.OnClosed(func() {
				chooser = nil
				state.ConnectionWindowClosed()
				window.Update(func() {})
			})
		}, func() {
			if chooser != nil {
				chooser.Close()
			}
		})
		state.SetConnectionWindowTitleUpdater(func(title string) {
			if chooser != nil {
				chooser.SetTitle(title)
				width, height := state.ConnectionWindowSize()
				chooser.SetContentSize(width, height)
				updateChooserIcon()
			}
		})
		state.SetSQLiteFilePicker(func() {
			version := state.EngineFileVersion()
			parent := chooser
			go func() {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Parent: parent,
					Title:  locales.Text("选择现有 SQLite 数据库文件"),
					Filters: []mygo.FileFilter{
						{Name: "SQLite databases", Extensions: []string{"db", "sqlite", "sqlite3"}},
					},
				})
				window.Update(func() {
					if err != nil {
						state.EngineFilePickerError(version)
						return
					}
					if len(paths) > 0 {
						state.SelectEngineFile(shell.SQLiteMainFile, -1, version, paths[0])
					}
				})
			}()
		})
		state.SetEngineFilePicker(func(kind shell.EngineFile, row int, version uint64) {
			parent := chooser
			if parent == nil {
				return
			}
			title := locales.Text("选择文件")
			var filters []mygo.FileFilter
			if kind == shell.DuckDBMainFile {
				title = locales.Text("选择现有 DuckDB 数据库文件")
				filters = []mygo.FileFilter{{Name: "DuckDB databases", Extensions: []string{"duckdb", "db"}}}
			}
			if kind == shell.H2MainFile || kind == shell.H2NewFile {
				title = locales.Text("选择 H2 数据库文件")
				filters = []mygo.FileFilter{{Name: "H2 databases", Extensions: []string{"mv.db", "h2.db"}}}
			}
			if kind == shell.AccessMainFile {
				title = locales.Text("选择现有 Access 数据库文件")
				filters = []mygo.FileFilter{{Name: "Microsoft Access", Extensions: []string{"mdb", "accdb"}}}
			}
			if kind == shell.AccessDriverPackageFile {
				title = locales.Text("导入 Access 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.DB2DriverPackageFile {
				title = locales.Text("导入 Db2 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.PhoenixDriverPackageFile {
				title = locales.Text("导入 Phoenix 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.DremioDriverPackageFile {
				title = locales.Text("导入 Dremio 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.SchemaAgentDriverPackageFile {
				title = locales.Text("导入驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.KylinDriverPackageFile {
				title = locales.Text("导入 Kylin 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.IRISDriverPackageFile {
				title = locales.Text("导入 IRIS 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.FirebirdDriverPackageFile {
				title = locales.Text("导入 Firebird 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.DatabendDriverPackageFile {
				title = locales.Text("导入 Databend 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.PrestoSQLDriverPackageFile {
				title = locales.Text("导入 PrestoSQL 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.TrinoDriverPackageFile {
				title = locales.Text("导入 Trino 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.ZooKeeperDriverPackageFile {
				title = locales.Text("导入 ZooKeeper 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.VastbaseCertificateFile {
				title = locales.Text("选择 Vastbase 客户端证书")
			}
			if kind == shell.VastbaseKeyFile {
				title = locales.Text("选择 Vastbase 客户端密钥")
			}
			if kind == shell.GBase8cCAFile {
				title = locales.Text("选择 GBase 8c CA 证书")
			}
			if kind == shell.DB2ServerCertificateFile {
				title = locales.Text("选择 Db2 服务器证书")
			}
			if kind == shell.HighGoCAFile {
				title = locales.Text("选择 HighGo CA 证书")
			}
			if kind == shell.VastbaseCAFile {
				title = locales.Text("选择 Vastbase CA 证书")
			}
			if kind == shell.TrinoCAFile {
				title = locales.Text("选择 Trino CA 证书")
			}
			if kind == shell.H2DriverPackageFile {
				title = locales.Text("导入 H2 驱动包")
				filters = []mygo.FileFilter{{Name: "NyaDB driver packages", Extensions: []string{"zip"}}}
			}
			if kind == shell.H2TLSCAFile {
				title = locales.Text("选择 H2 TLS CA 证书")
			}
			switch kind {
			case shell.PrestoSQLTrustStoreFile:
				title = locales.Text("选择 PrestoSQL 信任库")
			case shell.PrestoSQLKeyStoreFile:
				title = locales.Text("选择 PrestoSQL 客户端密钥库")
			case shell.DatabendCAFile:
				title = locales.Text("选择 Databend CA 证书")
			case shell.DatabendCertificateFile:
				title = locales.Text("选择 Databend 客户端证书")
			case shell.DatabendKeyFile:
				title = locales.Text("选择 Databend 客户端私钥")
			case shell.ZooKeeperCAFile:
				title = locales.Text("选择 ZooKeeper CA 证书")
			case shell.ZooKeeperCertificateFile:
				title = locales.Text("选择 ZooKeeper 客户端证书")
			case shell.ZooKeeperKeyFile:
				title = locales.Text("选择 ZooKeeper 客户端私钥")
			case shell.RQLiteCAFile:
				title = locales.Text("选择 RQLite CA 证书")
			case shell.RQLiteCertificateFile:
				title = locales.Text("选择 RQLite 客户端证书")
			case shell.RQLiteKeyFile:
				title = locales.Text("选择 RQLite 客户端私钥")
			}
			if kind == shell.H2CustomJARFile {
				title = locales.Text("选择 JDBC JAR")
				filters = []mygo.FileFilter{{Name: "JDBC JAR", Extensions: []string{"jar"}}}
			}
			go func() {
				var paths []string
				var err error
				if kind == shell.H2NewFile {
					var path string
					path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: parent, Title: locales.Text("创建 H2 数据库文件"), DefaultPath: "database.mv.db", Filters: filters})
					if path != "" {
						paths = []string{path}
					}
				} else {
					paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Title: title, Filters: filters})
				}
				window.Update(func() {
					if err != nil {
						state.EngineFilePickerError(version)
						return
					}
					if len(paths) > 0 {
						state.SelectEngineFile(kind, row, version, paths[0])
					}
				})
			}()
		})
		state.SetMySQLSettingsPicker(func() {
			go func() {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Parent:    chooser,
					Title:     locales.Text("选择 MySQL 设置位置"),
					Directory: true,
				})
				window.Update(func() {
					if err != nil {
						state.MySQLSettingsPickerError()
						return
					}
					if len(paths) != 0 {
						state.SelectMySQLSettingsDirectory(paths[0])
					}
				})
			}()
		})
		state.SetMySQLSSLFilePicker(func(kind shell.MySQLSSLFile) {
			// Capture the editing session. Discard a late selection if the
			// modal was closed and a different profile has since opened.
			version := state.MySQLSSLSessionVersion()
			parent := chooser
			if parent == nil {
				return
			}
			title := locales.Text("选择 SSL 文件")
			switch kind {
			case shell.MySQLSSLClientKey:
				title = locales.Text("选择客户端密钥")
			case shell.MySQLSSLClientCertificate:
				title = locales.Text("选择客户端证书")
			case shell.MySQLSSLCA:
				title = locales.Text("选择 CA 证书")
			}
			go func() {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Parent: parent,
					Title:  title,
				})
				window.Update(func() {
					if err != nil {
						state.MySQLSSLFilePickerError(version)
						return
					}
					if len(paths) > 0 {
						state.SelectMySQLSSLFile(kind, version, paths[0])
					}
				})
			}()
		})
		state.SetMySQLSSHKeyPicker(func() {
			version := state.MySQLSSHSessionVersion()
			parent := chooser
			if parent == nil {
				return
			}
			go func() {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Parent: parent,
					Title:  locales.Text("选择 SSH 私钥"),
				})
				window.Update(func() {
					if err != nil {
						state.MySQLSSHKeyPickerError(version)
						return
					}
					if len(paths) > 0 {
						state.SelectMySQLSSHPrivateKey(version, paths[0])
					}
				})
			}()
		})
		state.SetMySQLHTTPFilePicker(func(kind shell.MySQLHTTPFile) {
			version := state.MySQLHTTPSessionVersion()
			parent := chooser
			if parent == nil {
				return
			}
			title := locales.Text("选择 HTTP 证书文件")
			switch kind {
			case shell.MySQLHTTPClientKey:
				title = locales.Text("选择 HTTP 客户端密钥")
			case shell.MySQLHTTPClientCertificate:
				title = locales.Text("选择 HTTP 客户端证书")
			case shell.MySQLHTTPCA:
				title = locales.Text("选择 HTTP CA 证书")
			}
			go func() {
				paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Parent: parent,
					Title:  title,
				})
				window.Update(func() {
					if err != nil {
						state.MySQLHTTPFilePickerError(version)
						return
					}
					if len(paths) > 0 {
						state.SelectMySQLHTTPFile(kind, version, paths[0])
					}
				})
			}()
		})
	})
	return mygo.App.Run()
}

func setNativeAppearance(mode theme.Mode) {
	applyNativeGTKTheme(mode)
	switch mode {
	case theme.ModeLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case theme.ModeSystem:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	default:
		mygo.Theme.SetSource(mygo.ThemeDark)
	}
}
