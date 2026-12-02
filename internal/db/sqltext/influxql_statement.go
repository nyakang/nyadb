package sqltext

import "strings"

// InfluxQLStatementAt preserves native comments, quoted identifiers and regex
// literals. A slash after an operand is division; after a keyword/operator it
// starts a regex. This only locates editor boundaries, never validates a query.
func InfluxQLStatementAt(source string, cursor int) string {
	cursor = max(0, min(cursor, len(source)))
	type span struct{ start, end int }
	var parts []span
	start := 0
	operand := false
	for i := 0; i < len(source); {
		ch := source[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			i++
			continue
		}
		if i+1 < len(source) && source[i:i+2] == "--" {
			for i < len(source) && source[i] != '\n' {
				i++
			}
			continue
		}
		if ch == '\'' || ch == '"' || ch == '/' && !operand {
			quote := ch
			i++
			for i < len(source) {
				if source[i] == '\\' {
					i = min(i+2, len(source))
					continue
				}
				if source[i] == quote {
					i++
					break
				}
				i++
			}
			operand = true
			continue
		}
		if ch == ';' {
			parts = append(parts, span{start, i + 1})
			start = i + 1
			operand = false
			i++
			continue
		}
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch == '_' {
			word := i
			for i < len(source) && (source[i] >= 'a' && source[i] <= 'z' || source[i] >= 'A' && source[i] <= 'Z' || source[i] >= '0' && source[i] <= '9' || source[i] == '_') {
				i++
			}
			operand = true
			switch strings.ToUpper(source[word:i]) {
			case "SELECT", "FROM", "WHERE", "AND", "OR", "BY", "WITH", "KEY", "MEASUREMENT", "MEASUREMENTS", "INTO", "ON", "AS", "NOT":
				operand = false
			}
			continue
		}
		if ch >= '0' && ch <= '9' || ch == ')' || ch == ']' {
			operand = true
		} else if ch != '.' {
			operand = false
		}
		i++
	}
	parts = append(parts, span{start, len(source)})
	for _, p := range parts {
		if cursor >= p.start && cursor < p.end && strings.TrimSpace(source[p.start:p.end]) != "" {
			return source[p.start:p.end]
		}
	}
	for i := len(parts) - 1; i >= 0; i-- {
		p := parts[i]
		if p.end <= cursor && strings.TrimSpace(source[p.start:p.end]) != "" {
			return source[p.start:p.end]
		}
	}
	return ""
}
