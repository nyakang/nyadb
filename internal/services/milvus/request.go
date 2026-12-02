package milvus

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Request is one native same-origin REST operation, never a SQL statement list.
type Request struct {
	Method, Path string
	Body         []byte
}

func (r Request) Clone() Request { r.Body = bytes.Clone(r.Body); return r }

func validateRequest(r Request) error {
	switch r.Method {
	case "GET", "POST", "PUT", "DELETE":
	default:
		return ErrInvalid
	}
	if len(r.Body) > RequestLimit {
		return ErrBounds
	}
	if len(r.Path) == 0 || len(r.Path) > 8192 || !utf8.ValidString(r.Path) || !strings.HasPrefix(r.Path, "/") || strings.ContainsAny(r.Path, "\\#") || strings.IndexFunc(r.Path, func(ch rune) bool { return unicode.IsSpace(ch) || unicode.IsControl(ch) }) >= 0 {
		return ErrInvalid
	}
	u, err := url.Parse(r.Path)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.RawPath != "" || !utf8.ValidString(u.Path) || strings.Contains(u.Path, "//") {
		return ErrInvalid
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." || strings.ContainsAny(part, "\\%") || strings.IndexFunc(part, unicode.IsControl) >= 0 {
			return ErrInvalid
		}
	}
	if _, err = url.ParseQuery(u.RawQuery); err != nil {
		return ErrInvalid
	}
	if len(bytes.TrimSpace(r.Body)) != 0 && (!utf8.Valid(r.Body) || !json.Valid(r.Body)) {
		return ErrInvalid
	}
	return nil
}

func validName(name string) bool {
	return name != "" && len(name) <= 255 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

// ParseRequest follows the reference's collection shorthand (default database)
// and explicit method/path/JSON syntax. Explicit request bodies are not rewritten.
func ParseRequest(source string) (Request, error) {
	if len(source) == 0 || len(source) > RequestLimit || !utf8.ValidString(source) || strings.ContainsRune(source, 0) {
		return Request{}, ErrInvalid
	}
	text := strings.TrimSpace(source)
	head, body, _ := strings.Cut(text, "\n")
	parts := strings.Fields(head)
	if len(parts) > 0 {
		method := strings.ToUpper(parts[0])
		if method == "GET" || method == "POST" || method == "PUT" || method == "DELETE" {
			if len(parts) != 2 {
				return Request{}, ErrInvalid
			}
			path := parts[1]
			if !strings.HasPrefix(path, "/") {
				path = "/" + path
			}
			r := Request{Method: method, Path: path, Body: []byte(body)}
			if strings.TrimSpace(body) == "" {
				r.Body = nil
			}
			return r, validateRequest(r)
		}
	}
	if !validName(text) || strings.ContainsAny(text, "\r\n\t ") {
		return Request{}, ErrInvalid
	}
	bodyBytes, _ := json.Marshal(map[string]any{"dbName": "default", "collectionName": text, "filter": "", "limit": 100, "outputFields": []string{"*"}})
	return Request{Method: "POST", Path: "/v2/vectordb/entities/query", Body: bodyBytes}, nil
}

// ReadOnly recognizes exact native read routes. Unknown POST routes remain
// potential writes; neither a keyword inside JSON nor a URL suffix is enough.
func ReadOnly(r Request) bool {
	if validateRequest(r) != nil {
		return false
	}
	if r.Method == "GET" {
		return true
	}
	if r.Method != "POST" {
		return false
	}
	var body map[string]json.RawMessage
	if decode(r.Body, &body) != nil || body == nil {
		return false
	}
	switch r.Path {
	case "/v2/vectordb/databases/list", "/v2/vectordb/databases/describe",
		"/v2/vectordb/collections/list", "/v2/vectordb/collections/describe",
		"/v2/vectordb/collections/get_stats", "/v2/vectordb/collections/get_load_state",
		"/v2/vectordb/entities/query", "/v2/vectordb/entities/get", "/v2/vectordb/entities/search", "/v2/vectordb/entities/advanced_search",
		"/v2/vectordb/indexes/list", "/v2/vectordb/indexes/describe",
		"/v2/vectordb/partitions/list", "/v2/vectordb/partitions/has", "/v2/vectordb/partitions/get_stats",
		"/v2/vectordb/aliases/list", "/v2/vectordb/aliases/describe":
		return true
	}
	return false
}
