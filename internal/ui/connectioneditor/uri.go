package connectioneditor

import (
	"errors"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) BeginURI(group string) {
	s.Close()
	s.uriOpen, s.uriGroup = true, group
}

// BeginURIFromEditor parks the form in place, including invalid raw inputs and
// temporary secrets. No configuration or vault state changes until import.
func (s *State) BeginURIFromEditor() {
	if !s.active {
		return
	}
	s.cancelDriverWork()
	s.cancelMySQLConnectionTest()
	s.engineFileVersion++
	s.uriOpen, s.uriReturn = true, true
	s.uriGroup = s.connectionDraft.GroupName
	s.uriText, s.uriError = "", ""
	s.uriConfirm = false
}

func (s *State) ReturnFromURI() {
	if !s.uriReturn {
		s.Back()
		return
	}
	s.uriOpen, s.uriReturn, s.uriConfirm = false, false, false
	s.uriText, s.uriError, s.uriGroup = "", "", ""
	s.RefreshDriverPackages()
}
func (s *State) URIActive() bool { return s.uriOpen }

func (s *State) parseURI(raw string) (connections.URIImport, error) {
	raw = strings.TrimSpace(raw)
	if s.uriReturn && s.connectionDraft.Kind == connections.PrestoSQL && strings.HasPrefix(strings.ToLower(raw), "jdbc:presto:") {
		return connections.ParsePrestoSQLURI(raw)
	}
	if s.uriReturn && s.connectionDraft.Kind == connections.VictoriaMetrics {
		u, err := url.Parse(raw)
		if err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) {
			return connections.ParseVictoriaMetricsURI(raw)
		}
	}
	if s.uriReturn && s.connectionDraft.Kind == connections.DynamoDB {
		u, err := url.Parse(raw)
		if err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) {
			return connections.ParseDynamoDBURI(raw, s.connectionDraft)
		}
	}
	return connections.ParseURI(raw)
}

// ImportURI prepares a fresh editor only after the entire URI validates. A
// malformed URI leaves the current masked input available for correction.
func (s *State) ImportURI(raw string) error {
	parsed, err := s.parseURI(raw)
	if err != nil {
		return err
	}
	if _, registered := connections.Describe(parsed.Profile.Kind); !registered {
		return connections.ErrURI
	}
	if s.uriReturn && s.connectionDraft.Kind == connections.VictoriaMetrics && parsed.Profile.Kind == connections.VictoriaMetrics {
		u, _ := url.Parse(strings.TrimSpace(raw))
		if u != nil && !u.Query().Has("lookback") {
			parsed.Profile.VictoriaMetricsOptions.Lookback = s.connectionDraft.VictoriaMetricsOptions.Lookback
		}
	}
	group := s.uriGroup
	original, returning := s.connectionDraft, s.uriReturn
	customBase, customClass := s.h2CustomBase, s.h2CustomClass
	customPaths := append([]string(nil), s.h2CustomPaths...)
	s.Close()
	s.connectionDraft = parsed.Profile
	if returning {
		s.connectionDraft.ID, s.connectionDraft.Name = original.ID, original.Name
		s.connectionDraft.GroupName, s.connectionDraft.Starred = original.GroupName, original.Starred
		s.connectionDraft.Notes, s.connectionDraft.Color = original.Notes, original.Color
		s.connectionDraft.CreatedAt, s.connectionDraft.UpdatedAt = original.CreatedAt, original.UpdatedAt
		if original.Kind == connections.Trino && parsed.Profile.Kind == connections.Trino {
			s.connectionDraft.TrinoOptions.Mode = original.TrinoOptions.Mode
			s.connectionDraft.TrinoOptions.DriverVersion = original.TrinoOptions.DriverVersion
			s.connectionDraft.TrinoOptions.DriverSHA256 = original.TrinoOptions.DriverSHA256
			s.connectionDraft.TrinoOptions.DriverDirectory = original.TrinoOptions.DriverDirectory
		}
		if original.Kind == connections.PrestoSQL && parsed.Profile.Kind == connections.PrestoSQL {
			s.connectionDraft.PrestoSQLOptions.DriverVersion = original.PrestoSQLOptions.DriverVersion
			s.connectionDraft.PrestoSQLOptions.DriverSHA256 = original.PrestoSQLOptions.DriverSHA256
			s.connectionDraft.PrestoSQLOptions.DriverDirectory = original.PrestoSQLOptions.DriverDirectory
		}
		if original.Kind == connections.Access && parsed.Profile.Kind == connections.Access {
			s.connectionDraft.AccessOptions = original.AccessOptions
		}
		if original.Kind == connections.DB2 && parsed.Profile.Kind == connections.DB2 {
			s.connectionDraft.DB2Options = original.DB2Options
			// The URI parser only accepts explicit encrypted JCC properties.
			if parsed.Profile.TLSMode == "disable" {
				s.connectionDraft.TLSMode = original.TLSMode
			}
			if original.Host != parsed.Profile.Host || original.Port != parsed.Profile.Port || s.connectionDraft.TLSMode == "disable" {
				s.connectionDraft.DB2Options.CertificateFile = ""
			}
		}
		if original.Kind == connections.Phoenix && parsed.Profile.Kind == connections.Phoenix {
			a := original.PhoenixOptions
			if a.Mode != parsed.Profile.PhoenixOptions.Mode {
				a.Mode = parsed.Profile.PhoenixOptions.Mode
				a.DriverVersion, a.DriverSHA256 = "", ""
			}
			s.connectionDraft.PhoenixOptions = a
		}
		if original.Kind == connections.Dremio && parsed.Profile.Kind == connections.Dremio {
			a := original.DremioOptions
			if a.Mode != parsed.Profile.DremioOptions.Mode {
				a.Mode = parsed.Profile.DremioOptions.Mode
				a.DriverVersion, a.DriverSHA256 = "", ""
			}
			s.connectionDraft.DremioOptions = a
		}
		if original.Kind.IsSchemaAgent() && original.Kind == parsed.Profile.Kind {
			s.connectionDraft.SchemaAgentOptions = original.SchemaAgentOptions
			if original.Kind.SupportsSchemaAgentTLS() {
				// sslmode is the only allowed TLS query parameter.
				// An omitted mode must not downgrade a secure draft.
				if !strings.Contains(raw, "?") {
					s.connectionDraft.TLSMode = original.TLSMode
				}
				a := &s.connectionDraft.SchemaAgentOptions
				changedServer := original.Host != parsed.Profile.Host || original.Port != parsed.Profile.Port
				if !schemaAgentVerifiesServer(s.connectionDraft.TLSMode) || changedServer {
					a.CAFile = ""
				}
				if changedServer || original.Username != parsed.Profile.Username || original.TLSMode != s.connectionDraft.TLSMode || s.connectionDraft.TLSMode == "disable" {
					a.ClientCertFile, a.ClientKeyFile = "", ""
				}
			}
		}
		if original.Kind == connections.Kylin && parsed.Profile.Kind == connections.Kylin {
			s.connectionDraft.KylinOptions = original.KylinOptions
		}
		if original.Kind == connections.IRIS && parsed.Profile.Kind == connections.IRIS {
			s.connectionDraft.IRISOptions = original.IRISOptions
		}
		if original.Kind == connections.Firebird && parsed.Profile.Kind == connections.Firebird {
			s.connectionDraft.FirebirdOptions.DriverVersion = original.FirebirdOptions.DriverVersion
			s.connectionDraft.FirebirdOptions.DriverSHA256 = original.FirebirdOptions.DriverSHA256
			s.connectionDraft.FirebirdOptions.DriverDirectory = original.FirebirdOptions.DriverDirectory
		}
		if original.Kind == connections.Databend && parsed.Profile.Kind == connections.Databend {
			s.connectionDraft.DatabendOptions.DriverVersion = original.DatabendOptions.DriverVersion
			s.connectionDraft.DatabendOptions.DriverSHA256 = original.DatabendOptions.DriverSHA256
			s.connectionDraft.DatabendOptions.DriverDirectory = original.DatabendOptions.DriverDirectory
		}
		if original.Kind == connections.ZooKeeper && parsed.Profile.Kind == connections.ZooKeeper {
			s.connectionDraft.ZooKeeperOptions.DriverVersion = original.ZooKeeperOptions.DriverVersion
			s.connectionDraft.ZooKeeperOptions.DriverSHA256 = original.ZooKeeperOptions.DriverSHA256
			s.connectionDraft.ZooKeeperOptions.DriverDirectory = original.ZooKeeperOptions.DriverDirectory
		}
		if original.Kind == connections.H2 && parsed.Profile.Kind == connections.H2 {
			s.h2CustomBase, s.h2CustomClass, s.h2CustomPaths = customBase, customClass, customPaths
			// A URI changes connection parameters, not the explicit installed
			// package choice. A different/new kind still requires selection.
			s.connectionDraft.H2Options.DriverProfile = original.H2Options.DriverProfile
			s.connectionDraft.H2Options.DriverVersion = original.H2Options.DriverVersion
			s.connectionDraft.H2Options.DriverSHA256 = original.H2Options.DriverSHA256
			s.connectionDraft.H2Options.DriverDirectory = original.H2Options.DriverDirectory
			if original.H2Options.Mode == "ssl" && parsed.Profile.H2Options.Mode == "ssl" {
				s.connectionDraft.H2Options.TLSCAFile = original.H2Options.TLSCAFile
			}
		}
	}
	s.connectionDraft.GroupName = group
	s.initializeInputs()
	if returning && original.Kind == connections.InfluxDB && parsed.Profile.Kind == connections.InfluxDB {
		s.initializeConnectionConfigurations()
		s.loadSavedConnectionPasswords()
	}
	s.connectionSecret = parsed.Password
	s.dynamodbSessionToken = ""
	if parsed.Profile.Kind == connections.PrestoSQL {
		s.restorePrestoCredentials(parsed.PrestoSQLCredentials)
	}
	s.connectionSavePassword = false
	s.connectionEditorTab = 0
	s.connectionNameFocusPending = true
	s.active = true
	s.RefreshDriverPackages()
	return nil
}

func (s *State) URIView(c *ui.Context, width, height float32, imported func()) {
	if !s.uriOpen {
		return
	}
	ui.Column(c).Width(width).Height(height).Padding(20).Gap(12).Children(func() {
		ui.Text(c, locales.Text("通过 URI 新建连接")).Bold()
		ui.Text(c, locales.Text("支持关系数据库、MongoDB、Redis、Elasticsearch、Easysearch、Solr、CouchDB、Meilisearch、Qdrant、ChromaDB、Milvus、Weaviate、InfluxDB、InfluxDB 3、VictoriaMetrics 和 DynamoDB URI；导入后检查配置，不会自动连接。"))
		uri := ui.TextInput(c, &s.uriText).Password().Label(locales.Text("连接 URI")).Placeholder("mysql://host:3306/database").FillWidth()
		theme.BindNativeEdit(c, uri, "connection/uri", s.editFocus, s.editTarget, func() bool { return s.uriOpen }, true, true)
		ui.Text(c, locales.Text("URI 输入隐藏，密码仅进入临时编辑器；是否保存到密钥环由连接表单决定。"))
		if s.uriError != "" {
			ui.Text(c, s.uriError).TextColor(theme.Colors(c).Error)
		}
		ui.Box(c).Grow(1)
		ui.Row(c).Wrap().Gap(8).Justify(ui.End).Shrink(0).Children(func() {
			back := "返回连接类型"
			if s.uriReturn {
				back = "返回连接表单"
			}
			if ui.Button(c, locales.Text(back)).Clicked() {
				s.ReturnFromURI()
			}
			if ui.Button(c, locales.Text("取消")).Label(locales.Text("取消 URI 导入")).Clicked() {
				if s.uriReturn {
					s.ReturnFromURI()
				} else {
					s.Cancel()
				}
			}
			if ui.PrimaryButton(c, locales.Text("导入到连接表单")).Disabled(s.uriText == "").Clicked() {
				if _, err := s.parseURI(s.uriText); err != nil {
					s.uriError = locales.Text("连接 URI 无效，请检查格式、主机、端口和数据库。")
					if errors.Is(err, connections.ErrURIOptions) {
						s.uriError = locales.Text("URI 含有当前引擎不支持的选项，请在连接表单中配置。")
					}
				} else if s.uriReturn {
					s.uriConfirm = true
				} else if err := s.ImportURI(s.uriText); err == nil && imported != nil {
					imported()
				}
			}
		})
	})
	theme.Modal(c, &s.uriConfirm, func() {
		ui.Column(c).Width(440).MaxWidthPercent(95).Gap(12).Children(func() {
			ui.Text(c, locales.Text("替换连接配置？")).Bold()
			ui.Text(c, locales.Text("URI 将替换连接参数、高级选项和备用配置。名称与备注保留，保存前不会修改已有连接或密码。"))
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, locales.Text("取消")).Clicked() {
					s.uriConfirm = false
				}
				if ui.PrimaryButton(c, locales.Text("替换配置")).Clicked() {
					if err := s.ImportURI(s.uriText); err == nil && imported != nil {
						imported()
					}
				}
			})
		})
	})
}
