package sqltext

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// DB2ExplainQuery matches the DBX JCC agent's estimated-plan input. Preserve
// the original SQL, including doubled quotes and nested comments, and allow
// just one optional trailing terminator.
func DB2ExplainQuery(source string) (string, error) {
	invalid := errors.New("Db2 EXPLAIN requires one SELECT, WITH or VALUES query")
	if len(source) > 8<<20 || !utf8.ValidString(source) || strings.ContainsRune(source, 0) {
		return "", invalid
	}
	first, end := -1, -1
	for i := 0; i < len(source); {
		switch {
		case source[i] <= ' ':
			i++
		case strings.HasPrefix(source[i:], "--"):
			for i < len(source) && source[i] != '\n' && source[i] != '\r' {
				i++
			}
		case strings.HasPrefix(source[i:], "/*"):
			i += 2
			depth := 1
			for i < len(source) && depth > 0 {
				switch {
				case strings.HasPrefix(source[i:], "/*"):
					depth++
					i += 2
				case strings.HasPrefix(source[i:], "*/"):
					depth--
					i += 2
				default:
					i++
				}
			}
			if depth != 0 {
				return "", invalid
			}
		case end >= 0:
			return "", invalid
		case first < 0:
			first = i
			for i < len(source) && isOracleWord(source[i]) {
				i++
			}
			switch strings.ToUpper(source[first:i]) {
			case "SELECT", "WITH", "VALUES":
			default:
				return "", invalid
			}
		case source[i] == ';':
			end = i
			i++
		case source[i] == '\'' || source[i] == '"':
			delim := source[i]
			i++
			for {
				if i >= len(source) {
					return "", invalid
				}
				i++
				if source[i-1] != delim {
					continue
				}
				if i >= len(source) || source[i] != delim {
					break
				}
				i++
			}
		default:
			i++
		}
	}
	if first < 0 {
		return "", invalid
	}
	if end >= 0 {
		source = source[:end]
	}
	return strings.TrimSpace(source), nil
}
