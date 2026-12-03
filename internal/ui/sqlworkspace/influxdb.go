package sqlworkspace

import (
	"github.com/egoist/mygo/ui/editor"
	"github.com/nyakang/nyadb/locales"
	"strings"
)

func (d *Document) influxDB() bool {
	return d.commandDialect == "influxql" || d.commandDialect == "flux"
}
func (d *Document) flux() bool { return d.commandDialect == "flux" }

var influxQLLanguage = &editor.Language{Name: "InfluxQL", Extensions: []string{".influxql"}, TabSize: 2}
var fluxLanguage = &editor.Language{Name: "Flux", Extensions: []string{".flux"}, TabSize: 2}

// Native scripts and selections retain their original bytes, including comments.
func (d *Document) executionText(text string) string {
	if d.influxDB() || d.dynamodb() {
		if strings.TrimSpace(text) == "" {
			return ""
		}
		return text
	}
	return strings.TrimSpace(text)
}
func (d *Document) influxNotice() string {
	if d.result == nil || len(d.result.Steps) == 0 {
		return locales.Text("尚未执行")
	}
	if d.result.Recovery != nil {
		return sqlOutcomeNotice(*d.result)
	}
	for _, step := range d.result.Steps {
		switch step.State {
		case "uncertain":
			return locales.Text("原始执行结果不确定；后续读取不能替代原始回执")
		case "failed", "interrupted":
			return locales.Text("InfluxDB 执行未完整成功；请查看原始回执")
		case "not_started":
			return locales.Text("InfluxDB 请求尚未提交")
		}
	}
	if d.result.Truncated {
		return locales.Text("InfluxDB 结果显示不完整；请查看原始回执")
	}
	return locales.Text("InfluxDB 原生执行已确认")
}
