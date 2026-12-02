package weaviate

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
)

// Collection preserves the native class schema. Weaviate's public schema has
// no immutable incarnation ID, so Name is not a replacement-safe identity.
type Collection struct {
	Name   string
	Schema json.RawMessage
}

func validClass(s string) bool {
	if len(s) == 0 || len(s) > 255 || s[0] < 'A' || s[0] > 'Z' {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

func (c *Client) Collections(ctx context.Context) ([]Collection, Receipt, error) {
	r, e := c.Do(ctx, Request{Method: "GET", Path: "/v1/schema"})
	if e != nil {
		return nil, r, e
	}
	var body struct {
		Classes []json.RawMessage `json:"classes"`
	}
	if decode(r.Body, &body) != nil || body.Classes == nil {
		return nil, r, ErrProtocol
	}
	items := make([]Collection, 0, len(body.Classes))
	seen := map[string]bool{}
	for _, raw := range body.Classes {
		var item struct {
			Class string `json:"class"`
		}
		if decode(raw, &item) != nil || !validClass(item.Class) || seen[item.Class] {
			return nil, r, ErrProtocol
		}
		seen[item.Class] = true
		items = append(items, Collection{Name: item.Class, Schema: append(json.RawMessage(nil), raw...)})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, r, nil
}

func (c *Client) Collection(ctx context.Context, name string) (Collection, Receipt, error) {
	if !validClass(name) {
		return Collection{}, Receipt{}, ErrInvalid
	}
	r, e := c.Do(ctx, Request{Method: "GET", Path: "/v1/schema/" + url.PathEscape(name)})
	if e != nil {
		return Collection{}, r, e
	}
	var body struct {
		Class string `json:"class"`
	}
	if decode(r.Body, &body) != nil || body.Class != name {
		return Collection{}, r, ErrProtocol
	}
	return Collection{Name: name, Schema: append(json.RawMessage(nil), r.Body...)}, r, nil
}

// Objects performs one live page read. Offset and page length do not establish
// a stable snapshot, a total count or a collection incarnation.
func (c *Client) Objects(ctx context.Context, class, tenant string, offset, limit int) (Receipt, error) {
	if !validClass(class) || len(tenant) > 255 || offset < 0 || limit < 1 || limit > 1000 {
		return Receipt{}, ErrInvalid
	}
	q := url.Values{"class": {class}, "offset": {strconv.Itoa(offset)}, "limit": {strconv.Itoa(limit)}, "include": {"vector"}}
	if tenant != "" {
		q.Set("tenant", tenant)
	}
	return c.Do(ctx, Request{Method: "GET", Path: "/v1/objects?" + q.Encode()})
}
