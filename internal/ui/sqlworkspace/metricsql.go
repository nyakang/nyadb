package sqlworkspace

import (
	"github.com/egoist/mygo/ui/editor"
	"github.com/nyakang/nyadb/locales"
)

func (d *Document) metricsQL() bool { return d.commandDialect == "victoriametrics" }

// MetricsQL uses one complete expression, including comments and WITH clauses.
var metricsQLLanguage = &editor.Language{Name: "MetricsQL", Extensions: []string{".metricsql"}, TabSize: 2}

func (d *Document) metricsQLNotice() string {
	if d.result == nil || len(d.result.Steps) == 0 {
		return locales.Text("尚未执行")
	}
	switch d.result.Steps[len(d.result.Steps)-1].State {
	case "completed":
		return locales.Text("MetricsQL 读取已完成")
	case "interrupted":
		return locales.Text("MetricsQL 读取已中断；请查看原始回执")
	case "not_started":
		return locales.Text("MetricsQL 读取尚未提交")
	default:
		return locales.Text("MetricsQL 读取或结果处理失败；请查看原始回执")
	}
}
