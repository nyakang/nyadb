package dynamodb

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// partiqlKind classifies one original statement without rewriting literals.
// Syntax and execution semantics remain the native service's responsibility.
func partiqlKind(source string) (string, error) {
	if !utf8.ValidString(source) || utf8.RuneCountInString(source) > 8192 {
		return "", ErrInvalid
	}
	word := ""
	ended := false
	for i := 0; i < len(source); {
		if source[i] == ' ' || source[i] == '\t' || source[i] == '\r' || source[i] == '\n' {
			i++
			continue
		}
		if strings.HasPrefix(source[i:], "--") {
			for i < len(source) && source[i] != '\n' {
				i++
			}
			continue
		}
		if strings.HasPrefix(source[i:], "/*") {
			i += 2
			depth := 1
			for i < len(source) && depth > 0 {
				if strings.HasPrefix(source[i:], "/*") {
					depth++
					i += 2
					if depth > 32 {
						return "", ErrInvalid
					}
				} else if strings.HasPrefix(source[i:], "*/") {
					depth--
					i += 2
				} else {
					i++
				}
			}
			if depth != 0 {
				return "", ErrInvalid
			}
			continue
		}
		if ended {
			return "", ErrInvalid
		}
		if word == "" {
			start := i
			for i < len(source) && (source[i] >= 'A' && source[i] <= 'Z' || source[i] >= 'a' && source[i] <= 'z') {
				i++
			}
			word = strings.ToUpper(source[start:i])
			if word != "SELECT" && word != "INSERT" && word != "UPDATE" && word != "DELETE" {
				return "", ErrInvalid
			}
			if i < len(source) && (source[i] == '_' || source[i] >= '0' && source[i] <= '9' || source[i] >= 128) {
				return "", ErrInvalid
			}
			continue
		}
		if source[i] == ';' {
			ended = true
			i++
			continue
		}
		if source[i] == '\'' || source[i] == '"' || source[i] == '`' {
			quote := source[i]
			i++
			closed := false
			for i < len(source) {
				if quote == '`' && source[i] == '\\' && i+1 < len(source) {
					i += 2
					continue
				}
				if source[i] == quote {
					if i+1 < len(source) && source[i+1] == quote {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return "", ErrInvalid
			}
			continue
		}
		if source[i] == 0 {
			return "", ErrInvalid
		}
		i++
	}
	if word == "" {
		return "", ErrInvalid
	}
	return word, nil
}

func validatePartiQL(body map[string]json.RawMessage) (bool, error) {
	var statement string
	if json.Unmarshal(body["Statement"], &statement) != nil {
		return false, ErrInvalid
	}
	kind, err := partiqlKind(statement)
	if err != nil {
		return false, err
	}
	read := kind == "SELECT"
	for name, raw := range body {
		switch name {
		case "Statement":
		case "Parameters":
			var params []any
			if decodeNativeJSON(raw, &params, DocumentLimit) != nil || params == nil || len(params) > 100 {
				return false, ErrInvalid
			}
			for _, v := range params {
				if _, e := nativeValue(v, 0); e != nil {
					return false, e
				}
			}
		case "Limit":
			var n int
			if !read || json.Unmarshal(raw, &n) != nil || n < 1 || n > 1000 {
				return false, ErrInvalid
			}
		case "NextToken":
			var token string
			if !read || json.Unmarshal(raw, &token) != nil || len(token) == 0 || len(token) > 32768 {
				return false, ErrInvalid
			}
		case "ConsistentRead":
			var b bool
			if json.Unmarshal(raw, &b) != nil || string(raw) == "null" {
				return false, ErrInvalid
			}
		case "ReturnConsumedCapacity":
			var v string
			if json.Unmarshal(raw, &v) != nil || (v != "NONE" && v != "TOTAL" && v != "INDEXES") {
				return false, ErrInvalid
			}
		case "ReturnValuesOnConditionCheckFailure":
			var v string
			if json.Unmarshal(raw, &v) != nil || (v != "NONE" && v != "ALL_OLD") {
				return false, ErrInvalid
			}
		default:
			return false, ErrInvalid
		}
	}
	return read, nil
}

type ExecutionResult struct {
	Documents            []json.RawMessage
	Receipts             []Receipt
	ReadOnly, Incomplete bool
	// -1 means the service response did not establish an affected-row count.
	AffectedRows int64
	NextKey      json.RawMessage
}

// ExecutePartiQL follows native NextToken pages for a read, including empty
// filtered pages. A mutation is submitted exactly once and is never paginated.
func (c *Client) ExecutePartiQL(ctx context.Context, request Request, maxRows int) (ExecutionResult, error) {
	out := ExecutionResult{AffectedRows: -1, Documents: []json.RawMessage{}}
	if request.Operation != "ExecuteStatement" || maxRows < 1 || maxRows > 100000 {
		return out, ErrInvalid
	}
	var body map[string]json.RawMessage
	if decodeNativeJSON(request.Body, &body, RequestLimit) != nil || body == nil {
		return out, ErrInvalid
	}
	read, err := validatePartiQL(body)
	if err != nil {
		return out, err
	}
	out.ReadOnly = read
	seen := map[string]bool{}
	if token := body["NextToken"]; token != nil {
		var s string
		_ = json.Unmarshal(token, &s)
		seen[s] = true
	}
	pageLimit := 1000
	if raw := body["Limit"]; raw != nil {
		_ = json.Unmarshal(raw, &pageLimit)
	}
	bytesRead := 0
	fail := func(err error) (ExecutionResult, error) { out.Documents = nil; out.Incomplete = true; return out, err }
	for page := 0; page < 1000; page++ {
		if read {
			body["Limit"], _ = json.Marshal(min(pageLimit, maxRows-len(out.Documents)))
		}
		r, err := c.native(ctx, "ExecuteStatement", body)
		out.Receipts = append(out.Receipts, r)
		bytesRead += len(r.Body)
		if err != nil {
			return fail(err)
		}
		if bytesRead > ResponseLimit {
			return fail(ErrBounds)
		}
		var reply struct {
			Items            []json.RawMessage
			NextToken        string
			LastEvaluatedKey json.RawMessage
		}
		if decodeNativeJSON(r.Body, &reply, ResponseLimit) != nil {
			return fail(ErrProtocol)
		}
		for _, item := range reply.Items {
			if len(out.Documents) >= maxRows {
				out.Incomplete = true
				break
			}
			doc, e := ItemDocument(item)
			if e != nil {
				return fail(ErrProtocol)
			}
			out.Documents = append(out.Documents, doc)
		}
		lastKey := len(reply.LastEvaluatedKey) > 0 && string(reply.LastEvaluatedKey) != "{}" && string(reply.LastEvaluatedKey) != "null"
		out.Incomplete = out.Incomplete || reply.NextToken != "" || lastKey
		if !read || !out.Incomplete || reply.NextToken == "" || len(out.Documents) >= maxRows || page == 999 {
			return out, nil
		}
		if len(reply.NextToken) > 32768 || seen[reply.NextToken] {
			return fail(ErrProtocol)
		}
		seen[reply.NextToken] = true
		body["NextToken"], _ = json.Marshal(reply.NextToken)
		// Incompleteness is reevaluated at each page; an exhausted token chain
		// can finish after preceding pages, even when those pages were empty.
		out.Incomplete = false
	}
	return fail(ErrBounds)
}
