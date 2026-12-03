package sqlworkspace

import (
	"github.com/egoist/mygo/ui/editor"
	"github.com/nyakang/nyadb/locales"
)

func (d *Document) dynamodb() bool { return d.commandDialect == "dynamodb" }

// PartiQL and DBX documents are a single native request. Neither ordinary SQL
// splitting nor JSON formatting may rewrite their mixed-language source.
var dynamoDBLanguage = &editor.Language{Name: "DynamoDB", Extensions: []string{".dynamodb"}, TabSize: 2}

func dynamoDBCommandText(message string) string {
	switch message {
	case "请输入 MongoDB 命令":
		return locales.Text("请输入 DynamoDB PartiQL 或 DBX 请求")
	case "正在执行 MongoDB 命令":
		return locales.Text("正在执行 DynamoDB 请求")
	case "运行 MongoDB 命令":
		return locales.Text("运行完整或选中的 DynamoDB 请求")
	case "MongoDB 命令编辑器":
		return locales.Text("DynamoDB 请求编辑器")
	case "MongoDB 请使用原生 explain 命令":
		return locales.Text("DynamoDB 不支持 SQL EXPLAIN")
	case "连接已断开；MongoDB 命令已保留。请连接原配置，再以新会话继续；不会自动执行命令":
		return locales.Text("连接已断开；DynamoDB 请求已保留。请恢复原连接，不会自动执行请求")
	}
	return locales.Text("DynamoDB 请求")
}
