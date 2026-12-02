package chromadb

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Collection keeps UUID and name distinct. Native detail/delete routes use a
// name; record and update routes use UUID. Version/metadata are not CAS tokens.
type Collection struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Tenant    string          `json:"tenant"`
	Database  string          `json:"database"`
	Dimension *int            `json:"dimension"`
	Metadata  json.RawMessage `json:"metadata"`
	Original  json.RawMessage `json:"-"`
}

func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, ch := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if ch != '-' {
				return false
			}
		} else if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return false
		}
	}
	return true
}
func validName(s string) bool {
	return s != "" && len(s) <= 255 && utf8.ValidString(s) && s != "." && s != ".." && !strings.ContainsAny(s, "/\\%?#") && strings.IndexFunc(s, unicode.IsControl) < 0
}
func (c *Client) collectionsPath() string {
	return "/api/v2/tenants/" + url.PathEscape(c.config.Tenant) + "/databases/" + url.PathEscape(c.config.Database) + "/collections"
}
func (c *Client) collection(raw []byte) (Collection, error) {
	var v Collection
	if decode(raw, &v) != nil || !validUUID(v.ID) || !validName(v.Name) || v.Tenant != c.config.Tenant || v.Database != c.config.Database || v.Dimension != nil && *v.Dimension < 1 {
		return v, ErrProtocol
	}
	v.Original = bytes.Clone(raw)
	return v, nil
}

// Collections returns one bounded native offset page. It does not claim a
// stable snapshot or total count while collections are changing.
func (c *Client) Collections(ctx context.Context, offset, limit int) ([]Collection, Receipt, error) {
	if offset < 0 || limit < 1 || limit > 1000 {
		return nil, Receipt{}, ErrInvalid
	}
	r, e := c.Do(ctx, Request{Method: "GET", Path: c.collectionsPath() + "?offset=" + strconv.Itoa(offset) + "&limit=" + strconv.Itoa(limit)})
	if e != nil {
		return nil, r, e
	}
	var rows []json.RawMessage
	if decode(r.Body, &rows) != nil || rows == nil || len(rows) > limit {
		return nil, r, ErrProtocol
	}
	values := make([]Collection, 0, len(rows))
	ids, names := map[string]bool{}, map[string]bool{}
	for _, raw := range rows {
		v, e := c.collection(raw)
		if e != nil || ids[v.ID] || names[v.Name] {
			return nil, r, ErrProtocol
		}
		ids[v.ID] = true
		names[v.Name] = true
		values = append(values, v)
	}
	return values, r, nil
}

func (c *Client) Collection(ctx context.Context, name string) (Collection, Receipt, error) {
	if !validName(name) {
		return Collection{}, Receipt{}, ErrInvalid
	}
	r, e := c.Do(ctx, Request{Method: "GET", Path: c.collectionsPath() + "/" + url.PathEscape(name)})
	if e != nil {
		return Collection{}, r, e
	}
	v, e := c.collection(r.Body)
	if e == nil && v.Name != name {
		e = ErrIdentity
	}
	return v, r, e
}

// Records keeps the complete original arrays and query batches. A collection
// UUID belongs to the captured tenant/database; names never replace that UUID.
func (c *Client) Records(ctx context.Context, original Collection, operation string, body json.RawMessage) (Receipt, error) {
	if !validUUID(original.ID) || original.Tenant != c.config.Tenant || original.Database != c.config.Database || (operation != "get" && operation != "query" && operation != "add" && operation != "update" && operation != "upsert" && operation != "delete") {
		return Receipt{}, ErrInvalid
	}
	if len(bytes.TrimSpace(body)) == 0 || bytes.TrimSpace(body)[0] != '{' {
		return Receipt{}, ErrInvalid
	}
	return c.Do(ctx, Request{Method: "POST", Path: c.collectionsPath() + "/" + original.ID + "/" + operation, Body: bytes.Clone(body)})
}
