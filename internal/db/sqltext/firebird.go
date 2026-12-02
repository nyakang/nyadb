package sqltext

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// FirebirdMaxSourceBytes is the application execution bound, below the native
// Firebird 5 prepare limit of 10 MiB. Exported statements must also fit it.
const FirebirdMaxSourceBytes = 8 << 20

// SplitFirebird keeps nested PSQL blocks and CASE expressions in one request.
// SET TERM is a client delimiter directive and is never dispatched to Firebird.
// The quote lexer shares conventional and q-string rules with Oracle; execution
// and procedural boundaries below are Firebird-specific.
func SplitFirebird(source string) ([]string, error) {
	if len(source) > FirebirdMaxSourceBytes || !utf8.ValidString(source) || strings.ContainsRune(source, 0) {
		return nil, errors.New("invalid or oversized Firebird SQL")
	}
	ts, err := OracleTokens(source)
	if err != nil {
		return nil, errors.New("unterminated Firebird SQL quote or comment")
	}
	var out []string
	start, depth := 0, 0
	code, psql, begun, triggerOptions := false, false, false, false
	delimiter := ";"
	var head []string
	flush := func(end, next int) error {
		if code {
			if depth != 0 || psql && !begun && !triggerOptions {
				return errors.New("incomplete Firebird procedural block")
			}
			out = append(out, strings.TrimSpace(source[start:end]))
			if len(out) > 1024 {
				return errors.New("Firebird script exceeds 1024 statements")
			}
		}
		start, depth, code, psql, begun, triggerOptions, head = next, 0, false, false, false, false, nil
		return nil
	}
	for i := 0; i < len(ts); i++ {
		t := ts[i]
		if t.Comment {
			continue
		}
		if !code && Word(t, "SET") && i+1 < len(ts) && Word(ts[i+1], "TERM") {
			end := strings.Index(source[ts[i+1].End:], delimiter)
			if end < 0 {
				return nil, errors.New("unterminated Firebird SET TERM")
			}
			end += ts[i+1].End
			next := strings.TrimSpace(source[ts[i+1].End:end])
			if next == "" || len(next) > 16 || strings.ContainsAny(next, " \r\n\t'\"/") {
				return nil, errors.New("invalid Firebird terminator")
			}
			start = end + len(delimiter)
			delimiter = next
			for i+1 < len(ts) && ts[i+1].Start < start {
				i++
			}
			continue
		}
		if !t.Quoted && strings.HasPrefix(source[t.Start:], delimiter) && (delimiter != ";" || depth == 0 && (!psql || begun || triggerOptions)) {
			next := t.Start + len(delimiter)
			if err = flush(t.Start, next); err != nil {
				return nil, err
			}
			for i+1 < len(ts) && ts[i+1].Start < next {
				i++
			}
			continue
		}
		code = true
		if t.Quoted {
			continue
		}
		w := strings.ToUpper(t.Text)
		if len(head) < 6 {
			head = append(head, w)
		}
		if len(head) >= 2 && head[0] == "EXECUTE" && head[1] == "BLOCK" {
			psql = true
		}
		if len(head) >= 2 && (head[0] == "CREATE" || head[0] == "RECREATE" || head[0] == "ALTER") {
			for _, x := range head[1:] {
				switch x {
				case "PROCEDURE", "FUNCTION", "TRIGGER", "PACKAGE":
					psql = true
				}
			}
		}
		// ALTER TRIGGER may change activation, event, position or security
		// without replacing its PSQL body. AS starts a replacement body and
		// restores the normal declaration/nested-block termination rules.
		if len(head) == 2 && head[0] == "ALTER" && head[1] == "TRIGGER" {
			triggerOptions = true
		}
		if psql && w == "AS" && depth == 0 {
			triggerOptions = false
		}
		if psql {
			if w == "BEGIN" {
				depth++
				begun = true
			} else if w == "CASE" {
				depth++
			} else if w == "END" {
				depth--
				if depth < 0 {
					return nil, errors.New("unbalanced Firebird procedural block")
				}
			}
		}
	}
	if err = flush(len(source), len(source)); err != nil {
		return nil, err
	}
	return out, nil
}

// FirebirdStatementAt keeps the same complete PSQL unit as execution, excluding
// client SET TERM directives. It never falls back to generic semicolon splitting.
func FirebirdStatementAt(source string, offset int) string {
	parts, err := SplitFirebird(source)
	if err != nil {
		return source
	}
	at := 0
	for _, part := range parts {
		start := strings.Index(source[at:], part) + at
		end := start + len(part)
		if offset <= end {
			return part
		}
		at = end
	}
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return ""
}
