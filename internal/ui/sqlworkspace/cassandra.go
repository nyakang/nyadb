package sqlworkspace

import (
	"github.com/egoist/mygo/ui/editor"
	"github.com/nyakang/nyadb/locales"
	"strings"
)

func (d *Document) queryText(text string) string {
	if d.influxDB() {
		name := "InfluxQL"
		if d.flux() {
			name = "Flux"
		}
		text = strings.ReplaceAll(text, "SQL", name)
	}
	if d.metricsQL() {
		text = strings.ReplaceAll(text, "SQL", "MetricsQL")
	}
	if d.cql() {
		text = strings.ReplaceAll(text, "SQL", "CQL")
	}
	if d.ngql() {
		return strings.ReplaceAll(locales.Text(text), "SQL", "nGQL")
	}
	if d.cypher() {
		text = strings.ReplaceAll(text, "SQL", "Cypher")
	}
	return locales.Text(text)
}

func (d *Document) cql() bool { return d.commandDialect == "cassandra" }

// Restore and rebind choose the dialect from the original profile, before any
// explicit session recovery. This changes presentation and dispatch only.
func (s *State) applyQueryDialect(d *Document, profile int64) {
	if s.deps.QueryDialect == nil || d == nil || d.Editor == nil {
		return
	}
	s.applyDocumentDialect(d, s.deps.QueryDialect(profile))
}

func (s *State) applyDocumentDialect(d *Document, dialect string) {
	d.commandDialect = dialect
	d.queryLanguage = ""
	if d.influxDB() || dialect == "milvus" || d.dynamodb() {
		d.queryLanguage = dialect
	}
	d.nativeCommands = d.dynamodb() || d.restRequests() || d.commandDialect == "mongodb" || d.commandDialect == "redis"
	if d.dynamodb() {
		d.Editor.Buffer.SetLanguage(dynamoDBLanguage)
		return
	}
	if d.influxDB() {
		language := influxQLLanguage
		if d.flux() {
			language = fluxLanguage
		}
		d.Editor.Buffer.SetLanguage(language)
		return
	}
	if d.metricsQL() {
		d.Editor.Buffer.SetLanguage(metricsQLLanguage)
		return
	}
	language := "SQL"
	if d.nativeCommands {
		language = "JSON"
	}
	if d.cypher() {
		d.Editor.Buffer.SetLanguage(cypherLanguage)
		return
	}
	d.Editor.Buffer.SetLanguage(editor.LanguageNamed(language))
}
