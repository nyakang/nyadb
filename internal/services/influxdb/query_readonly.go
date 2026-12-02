package influxdb

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/nyakang/nyadb/internal/db/jsondocument"
)

// This only proves a conservative read subset; it never rewrites or rejects
// the original language. Regex/unknown forms remain potentially mutating.
func influxQLReadOnly(source string) bool {
	beginning, saw := true, false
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
		if ch == '/' {
			return false
		}
		if ch == ';' {
			beginning = true
			i++
			continue
		}
		if ch == '\'' || ch == '"' {
			if beginning {
				return false
			}
			quote := ch
			i++
			closed := false
			for i < len(source) {
				if source[i] == '\\' {
					i += 2
					continue
				}
				if source[i] == quote {
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return false
			}
			continue
		}
		if ch > 127 {
			return false
		}
		if unicode.IsLetter(rune(ch)) || ch == '_' {
			start := i
			for i < len(source) && (source[i] >= 'a' && source[i] <= 'z' || source[i] >= 'A' && source[i] <= 'Z' || source[i] >= '0' && source[i] <= '9' || source[i] == '_') {
				i++
			}
			word := strings.ToUpper(source[start:i])
			if word == "INTO" {
				return false
			}
			if beginning {
				if word != "SELECT" && word != "SHOW" {
					return false
				}
				beginning = false
				saw = true
			}
			continue
		}
		if beginning {
			return false
		}
		i++
	}
	return saw
}

var fluxPureCalls = map[string]bool{}

func init() {
	for _, name := range strings.Fields("from range filter map keep drop group distinct sort limit count sum mean min max first last aggregateWindow window pivot union join findRecord getRecord getColumn fill rename yield length contains bool int uint float string time duration now set difference derivative elapsed cumulativeSum reduce quantile median histogram integral sample tail top bottom unique keys columns") {
		fluxPureCalls[name] = true
	}
}

// Native AST parsing has no query execution. Only a closed set of pure AST
// nodes and unshadowed builtin calls proves read-only; unknown programs retain
// their full execution support but are blocked behind an uncertain write.
func (c *Client) fluxReadOnly(ctx context.Context, source string) (bool, Receipt, error) {
	body, _ := json.Marshal(struct {
		Query string `json:"query"`
	}{source})
	r, err := c.read(ctx, "POST", "/api/v2/query/ast", body, "application/json", "application/json")
	if err != nil {
		return false, r, err
	}
	var response map[string]any
	if jsondocument.Decode(r.Body, &response, ResponseLimit) != nil {
		return false, r, c.decoded(ErrProtocol)
	}
	ast, ok := response["ast"].(map[string]any)
	if !ok || ast["type"] != "Package" {
		return false, r, c.decoded(ErrProtocol)
	}
	files, ok := ast["files"].([]any)
	if !ok || len(files) != 1 {
		return false, r, nil
	}
	file, ok := files[0].(map[string]any)
	if !ok {
		return false, r, nil
	}
	location, ok := file["location"].(map[string]any)
	if !ok || location["source"] != source {
		return false, r, nil
	}
	if failures, ok := response["errors"]; ok && failures != nil {
		if list, ok := failures.([]any); !ok || len(list) > 0 {
			return false, r, nil
		}
	}
	return pureFluxAST(ast), r, nil
}

func pureFluxAST(ast any) bool {
	switch node := ast.(type) {
	case []any:
		for _, child := range node {
			if !pureFluxAST(child) {
				return false
			}
		}
		return true
	case map[string]any:
		kind, _ := node["type"].(string)
		switch kind {
		case "Package", "File", "ExpressionStatement", "PipeExpression", "Identifier", "ObjectExpression", "Property", "StringLiteral", "IntegerLiteral", "FloatLiteral", "BooleanLiteral", "DateTimeLiteral", "DurationLiteral", "Duration", "RegexpLiteral", "BinaryExpression", "UnaryExpression", "LogicalExpression", "MemberExpression", "IndexExpression", "ArrayExpression", "ConditionalExpression", "PipeLiteral", "InterpolatedStringLiteral", "TextPart", "StringExpression":
		case "CallExpression":
			callee, ok := node["callee"].(map[string]any)
			if !ok || callee["type"] != "Identifier" {
				return false
			}
			name, _ := callee["name"].(string)
			if !fluxPureCalls[name] {
				return false
			}
		case "FunctionExpression":
			params, ok := node["params"].([]any)
			if !ok {
				return false
			}
			for _, value := range params {
				p, ok := value.(map[string]any)
				if !ok {
					return false
				}
				key, ok := p["key"].(map[string]any)
				if !ok {
					return false
				}
				name, _ := key["name"].(string)
				if fluxPureCalls[name] {
					return false
				}
			}
		default:
			return false
		}
		for name, child := range node {
			if name == "location" || name == "type" || name == "metadata" {
				continue
			}
			if !pureFluxAST(child) {
				return false
			}
		}
		return true
	default:
		return true
	}
}
