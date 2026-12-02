package chromadb

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

func validateRequest(r Request) error {
	switch r.Method {
	case "GET", "POST", "PUT", "DELETE":
	default:
		return ErrInvalid
	}
	if len(r.Body) > RequestLimit {
		return ErrBounds
	}
	if r.Method == "GET" && len(r.Body) != 0 || len(r.Path) > 8192 || !utf8.ValidString(r.Path) || !strings.HasPrefix(r.Path, "/api/v2/") || strings.ContainsAny(r.Path, "\\#") || strings.IndexFunc(r.Path, func(ch rune) bool { return unicode.IsSpace(ch) || unicode.IsControl(ch) }) >= 0 {
		return ErrInvalid
	}
	u, e := url.Parse(r.Path)
	if e != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" || u.Fragment != "" || !utf8.ValidString(u.Path) || strings.Contains(u.Path, "//") {
		return ErrInvalid
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." || strings.ContainsAny(part, "\\%") || strings.IndexFunc(part, unicode.IsControl) >= 0 {
			return ErrInvalid
		}
	}
	if _, e = url.ParseQuery(u.RawQuery); e != nil {
		return ErrInvalid
	}
	if len(bytes.TrimSpace(r.Body)) > 0 && (!utf8.Valid(r.Body) || !json.Valid(r.Body)) {
		return ErrInvalid
	}
	return nil
}

// ParseRequest accepts one same-endpoint REST request; JSON is never split as SQL.
func ParseRequest(source string) (Request, error) {
	if len(source) == 0 || len(source) > RequestLimit || !utf8.ValidString(source) || strings.ContainsRune(source, 0) {
		return Request{}, ErrInvalid
	}
	head, body, _ := strings.Cut(source, "\n")
	parts := strings.Fields(head)
	if len(parts) != 2 {
		return Request{}, ErrInvalid
	}
	r := Request{Method: strings.ToUpper(parts[0]), Path: parts[1], Body: []byte(body)}
	if len(bytes.TrimSpace(r.Body)) == 0 {
		r.Body = nil
	}
	return r, validateRequest(r)
}

func (c *Client) readOnly(r Request) bool {
	if r.Method == "GET" {
		return true
	}
	if r.Method != "POST" {
		return false
	}
	u, e := url.Parse(r.Path)
	if e != nil || u.RawQuery != "" || u.RawPath != "" {
		return false
	}
	prefix := c.collectionsPath() + "/"
	if !strings.HasPrefix(r.Path, prefix) {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(r.Path, prefix), "/")
	return len(parts) == 2 && validUUID(parts[0]) && (parts[1] == "get" || parts[1] == "query")
}
