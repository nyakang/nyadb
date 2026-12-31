package connectioneditor

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

func (s *State) editorSchemaAgentFields(c *ui.Context, labelWidth, fieldWidth float32) {
	p := &s.connectionDraft
	a := &p.SchemaAgentOptions
	s.editorInputRow(c, "数据库：", "目标数据库名", &p.Database, labelWidth, fieldWidth)
	s.managedLoginFields(c, labelWidth, fieldWidth, &s.schemaAgentDriverChoice, &a.DriverVersion, &a.DriverSHA256, "数据库驱动包", SchemaAgentDriverPackageFile, s.selectSchemaAgentDriver)
	if p.Kind == connections.GBase8s {
		ui.Text(c, locales.Text("GBase 8s 当前仅支持未加密连接，服务名为 gbase8s。")).Wrap()
	} else if p.Kind == connections.GBase8a {
		ui.Text(c, locales.Text("GBase 8a 的 EXPRESS 表允许主键重复。数据表格只读，当前仅支持未加密连接。")).Wrap()
	} else if p.Kind == connections.Cache {
		ui.Text(c, locales.Text("Caché 当前仅支持未加密连接。请在 SQL 中写明架构名。")).Wrap()
	} else if p.Kind == connections.UXDB {
		ui.Text(c, locales.Text("UXDB 当前仅支持未加密连接。表格只读，执行 SQL 仍受数据库权限控制。")).Wrap()
	} else if p.Kind == connections.Vertica {
		ui.Text(c, locales.Text("Vertica 当前仅支持未加密连接。编辑数据需要已启用的主键约束。")).Wrap()
	} else if p.Kind == connections.HighGo {
		ui.Text(c, locales.Text("可在高级设置中配置 TLS。数据库名需与瀚高服务器返回的名称一致。")).Wrap()
		schemaAgentTLSHint(c, p.TLSMode)
	} else if p.Kind == connections.Vastbase {
		ui.Text(c, locales.Text("Vastbase 支持 PG、A、B 和 MSSQL 模式。可在高级设置中配置 TLS。")).Wrap()
		schemaAgentTLSHint(c, p.TLSMode)
	} else if p.Kind == connections.GBase8c {
		ui.Text(c, locales.Text("GBase 8c 支持 A、B、C 和 PG 模式。可在高级设置中配置 TLS。")).Wrap()
		schemaAgentTLSHint(c, p.TLSMode)
	} else if p.Kind == connections.Oscar {
		ui.Text(c, locales.Text("神通当前仅支持未加密连接。数据库名需与服务器返回的名称一致。")).Wrap()
	} else if p.Kind == connections.Xugu {
		ui.Text(c, locales.Text("虚谷当前仅支持未加密连接。数据库名需与服务器返回的名称一致。")).Wrap()
	} else {
		ui.Text(c, locales.Text("崖山当前仅支持未加密连接。选择模式不会切换 SQL 默认模式，请使用模式名限定表名。")).Wrap()
	}
}

func (s *State) selectSchemaAgentDriver(d connections.ManagedDriver) {
	kind := s.connectionDraft.Kind
	if !kind.IsSchemaAgent() || d.Key != string(kind) || !d.Supports(string(kind)) || d.JDBCClass != "" {
		s.driverWork.message = "驱动包与所选数据库不匹配。"
		return
	}
	s.cancelMySQLConnectionTest()
	a := &s.connectionDraft.SchemaAgentOptions
	a.DriverVersion, a.DriverSHA256, a.DriverDirectory = d.Version, d.SHA256, d.Directory
	s.schemaAgentDriverChoice, s.driverWork.message = d.Version, ""
}

var schemaAgentTimeoutLabels = [2]string{"连接超时（秒）", "查询超时（秒）"}

func schemaAgentTLSProduct(kind connections.Kind) (string, EngineFile) {
	switch kind {
	case connections.Vastbase:
		return "Vastbase", VastbaseCAFile
	case connections.HighGo:
		return "HighGo", HighGoCAFile
	case connections.GBase8c:
		return "GBase 8c", GBase8cCAFile
	}
	return "", -1
}

func schemaAgentVerifiesServer(mode string) bool {
	return mode == "verify-ca" || mode == "verify-full"
}

func schemaAgentTLSHint(c *ui.Context, mode string) {
	switch mode {
	case "verify-full":
		ui.Text(c, locales.Text("verify-full 校验证书链和主机名。")).Wrap()
	case "verify-ca":
		ui.Text(c, locales.Text("verify-ca 仅校验证书链，不校验主机名。")).Wrap()
	case "prefer":
		ui.Text(c, locales.Text("prefer 优先使用 TLS，不校验服务器身份，可能回退到明文连接。")).Wrap()
	case "require":
		ui.Text(c, locales.Text("require 仅加密连接，不校验服务器身份。")).Wrap()
	default:
		ui.Text(c, locales.Text("disable 使用未加密连接。")).Wrap()
	}
}

func (s *State) schemaAgentOptions(c *ui.Context, width float32, tab string) bool {
	if tab != "高级" {
		return false
	}
	theme.Form(c, connectionScaledFormWidth(c, width), func() {
		if p := &s.connectionDraft; p.Kind.SupportsSchemaAgentTLS() {
			a := &p.SchemaAgentOptions
			oldMode := p.TLSMode
			product, picker := schemaAgentTLSProduct(p.Kind)
			theme.Field(c, locales.Text("TLS 模式："), func() {
				connectionFormSelect(c, &p.TLSMode, p.Kind.SchemaAgentTLSModes(), product+" TLS 模式", 180, false)
			})
			if oldMode != p.TLSMode {
				s.cancelMySQLConnectionTest()
				s.engineFileVersion++
				if !schemaAgentVerifiesServer(p.TLSMode) {
					a.CAFile = ""
				}
				if p.TLSMode == "disable" {
					a.ClientCertFile, a.ClientKeyFile = "", ""
				}
			}
			schemaAgentTLSHint(c, p.TLSMode)
			const fileWidth = connectionFormMaxWidth - connectionFormLabelWidth
			if schemaAgentVerifiesServer(p.TLSMode) {
				s.nativeTLSFile(c, "CA 证书", product+" CA 证书", &a.CAFile, picker, fileWidth)
			}
			if p.Kind == connections.Vastbase && p.TLSMode != "disable" {
				s.nativeTLSFile(c, "客户端证书", "Vastbase 客户端证书", &a.ClientCertFile, VastbaseCertificateFile, fileWidth)
				s.nativeTLSFile(c, "客户端密钥", "Vastbase 客户端密钥", &a.ClientKeyFile, VastbaseKeyFile, fileWidth)
				ui.Text(c, locales.Text("如需双向 TLS，请同时选择 PEM 格式的客户端证书和私钥。")).Wrap()
			}
		}
		for i, label := range schemaAgentTimeoutLabels {
			s.editorInputRow(c, label, label, &s.schemaAgentNumbers[i], connectionFormLabelWidth, 120)
		}
	})
	return true
}
func (s *State) validateSchemaAgentDraft(p connections.Profile) (connections.Profile, error) {
	a := &p.SchemaAgentOptions
	for i, v := range []*int{&a.ConnectTimeoutSeconds, &a.QueryTimeoutSeconds} {
		n, e := strconv.Atoi(strings.TrimSpace(s.schemaAgentNumbers[i]))
		if e != nil || i == 0 && (n < 1 || n > 300) || i == 1 && (n < 0 || n > 3600) {
			return p, fieldError(schemaAgentTimeoutLabels[i], "高级", "请检查连接和查询超时设置")
		}
		*v = n
	}
	if p.Kind.SupportsSchemaAgentTLS() && !connections.ValidSchemaAgentTLSFile(a.CAFile) {
		product, _ := schemaAgentTLSProduct(p.Kind)
		return p, fieldError(product+" CA 证书", "高级", "请填写 CA 证书的绝对路径或留空")
	}
	if p.Kind == connections.Vastbase {
		if !connections.ValidSchemaAgentTLSFile(a.ClientCertFile) || a.ClientCertFile == "" && a.ClientKeyFile != "" {
			return p, fieldError("Vastbase 客户端证书", "高级", "请填写客户端证书和密钥的绝对路径或同时留空")
		}
		if !connections.ValidSchemaAgentTLSFile(a.ClientKeyFile) || a.ClientKeyFile == "" && a.ClientCertFile != "" {
			return p, fieldError("Vastbase 客户端密钥", "高级", "请填写客户端证书和密钥的绝对路径或同时留空")
		}
	}
	if a.DriverVersion == "" || a.DriverSHA256 == "" {
		return p, fieldError("数据库驱动包", "常规", "请选择或导入匹配的数据库驱动包")
	}
	if !connections.ValidSchemaAgentPassword(p.Kind, s.connectionSecret) {
		return p, fieldError("连接密码", "常规", "请检查连接密码是否包含不支持的字符")
	}
	checked, err := connections.NormalizeProfile(p)
	if err != nil {
		return p, fieldError("目标数据库名", "常规", "请检查主机、数据库名和用户名")
	}
	return checked, nil
}
