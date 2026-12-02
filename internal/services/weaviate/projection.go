package weaviate

import (
	"net/url"
	"sort"
)

// Projection is only a display of an original receipt. Flattened values never
// replace colliding native fields; the wrapper remains when keys collide.
type Projection struct {
	Columns []string
	Rows    [][]any
}

func flatten(row map[string]any, wrapper string) map[string]any {
	nested, ok := row[wrapper].(map[string]any)
	if !ok {
		return row
	}
	for k := range nested {
		if _, exists := row[k]; exists {
			return row
		}
	}
	delete(row, wrapper)
	for k, v := range nested {
		row[k] = v
	}
	return row
}

func nativeErrors(r Receipt) bool {
	u, e := url.Parse(r.Request.Path)
	if e != nil {
		return false
	}
	var body any
	if decode(r.Body, &body) != nil {
		return false
	}
	if r.Request.Method == "POST" && u.Path == "/v1/graphql" {
		obj, ok := body.(map[string]any)
		if !ok {
			return true
		}
		if errors, exists := obj["errors"]; exists && errors != nil {
			list, ok := errors.([]any)
			return !ok || len(list) > 0
		}
	}
	if r.Request.Method == "POST" && (u.Path == "/v1/batch/objects" || u.Path == "/v1/batch/references") {
		rows, ok := body.([]any)
		if !ok {
			return true
		}
		for _, v := range rows {
			row, ok := v.(map[string]any)
			if !ok {
				return true
			}
			result, ok := row["result"].(map[string]any)
			if !ok {
				return true
			}
			if result["status"] != "SUCCESS" {
				return true
			}
		}
	}
	return false
}

// Project recognizes only the original response's endpoint. Other objects,
// schemas and aggregates retain native nested JSON instead of losing fields.
// Multiple GraphQL Get aliases remain together in the unflattened envelope.
func Project(r Receipt) (Projection, error) {
	if !r.ResponseComplete || r.Status < 200 || r.Status >= 300 {
		return Projection{}, ErrProtocol
	}
	var body any
	if decode(r.Body, &body) != nil {
		return Projection{}, ErrProtocol
	}
	if nativeErrors(r) {
		return Projection{}, ErrBusiness
	}
	u, e := url.Parse(r.Request.Path)
	if e != nil {
		return Projection{}, ErrInvalid
	}
	var rows []any
	wrapper := ""
	if obj, ok := body.(map[string]any); ok {
		if r.Request.Method == "GET" && u.Path == "/v1/objects" {
			rows, _ = obj["objects"].([]any)
			wrapper = "properties"
		}
		if r.Request.Method == "POST" && u.Path == "/v1/graphql" {
			if data, ok := obj["data"].(map[string]any); ok && len(data) == 1 {
				if get, ok := data["Get"].(map[string]any); ok && len(get) == 1 {
					for _, v := range get {
						rows, _ = v.([]any)
						wrapper = "_additional"
					}
				}
			}
		}
	}
	if rows == nil {
		if list, ok := body.([]any); ok {
			rows = list
		} else {
			rows = []any{body}
		}
	}
	docs := make([]map[string]any, len(rows))
	keys := map[string]bool{}
	for i, value := range rows {
		obj, ok := value.(map[string]any)
		if !ok {
			obj = map[string]any{"value": value}
		}
		if wrapper != "" {
			obj = flatten(obj, wrapper)
		}
		docs[i] = obj
		for k := range obj {
			keys[k] = true
		}
	}
	p := Projection{Columns: make([]string, 0, len(keys)), Rows: make([][]any, len(docs))}
	for k := range keys {
		p.Columns = append(p.Columns, k)
	}
	sort.Strings(p.Columns)
	for i, doc := range docs {
		p.Rows[i] = make([]any, len(p.Columns))
		for j, k := range p.Columns {
			p.Rows[i][j] = doc[k]
		}
	}
	return p, nil
}
