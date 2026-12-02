package sqlworkspace

import "github.com/nyakang/nyadb/locales"

func (d *Document) influxDB3() bool { return d.commandDialect == "influxdb3" }

// Native empty JSON has no column schema. It is still a read response, never
// an acknowledgement that a mutation affected zero rows.
func (d *Document) influxDB3Notice() string {
	if d.result == nil || len(d.result.Steps) == 0 {
		return locales.Text("尚未执行")
	}
	switch d.result.Steps[len(d.result.Steps)-1].State {
	case "completed":
		return locales.Text("InfluxDB 3 读取已完成")
	case "interrupted":
		return locales.Text("InfluxDB 3 读取已中断；请查看原始回执")
	case "not_started":
		return locales.Text("InfluxDB 3 读取尚未提交")
	default:
		return locales.Text("InfluxDB 3 读取或结果处理失败；请查看原始回执")
	}
}
