package milvus

import (
	"encoding/json"
	"fmt"
	"sort"
)

// BusinessError keeps the native error code. The complete original message and
// response remain in the receipt, rather than being flattened into a UI error.
type BusinessError struct{ Code int64 }

func (e *BusinessError) Error() string {
	return fmt.Sprintf("Milvus native error %d; inspect original receipt", e.Code)
}

func envelope(raw []byte) (map[string]json.RawMessage, error) {
	var body map[string]json.RawMessage
	if decode(raw, &body) != nil || body == nil {
		return nil, ErrProtocol
	}
	var code json.Number
	if decode(body["code"], &code) != nil {
		return body, ErrProtocol
	}
	n, err := code.Int64()
	if err != nil {
		return body, ErrProtocol
	}
	if n != 0 && n != 200 {
		return body, &BusinessError{Code: n}
	}
	return body, nil
}

// Projection is a display of a receipt, not a replacement for its original
// envelope. Numbers remain json.Number and arrays/objects remain nested JSON.
type Projection struct {
	Columns []string
	Rows    [][]any
}

func Project(r Receipt) (Projection, error) {
	if !r.ResponseComplete || r.Status < 200 || r.Status >= 300 {
		return Projection{}, ErrProtocol
	}
	body, err := envelope(r.Body)
	if err != nil {
		return Projection{}, err
	}
	var data any
	if raw := body["data"]; raw != nil {
		if err = decode(raw, &data); err != nil {
			return Projection{}, err
		}
	}
	rows, array := data.([]any)
	if !array {
		// A management response and its row counts are not entity rows.
		return Projection{Columns: []string{"status", "response"}, Rows: [][]any{{json.Number(fmt.Sprint(r.Status)), string(r.Body)}}}, nil
	}
	docs := make([]map[string]any, len(rows))
	keys := map[string]bool{}
	for i, value := range rows {
		obj, ok := value.(map[string]any)
		if !ok {
			obj = map[string]any{"value": value}
		}
		docs[i] = obj
		for key := range obj {
			keys[key] = true
		}
	}
	p := Projection{Columns: make([]string, 0, len(keys)), Rows: make([][]any, len(rows))}
	for key := range keys {
		p.Columns = append(p.Columns, key)
	}
	sort.Strings(p.Columns)
	for i, doc := range docs {
		p.Rows[i] = make([]any, len(p.Columns))
		for j, key := range p.Columns {
			p.Rows[i][j] = doc[key]
		}
	}
	return p, nil
}
