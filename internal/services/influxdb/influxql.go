package influxdb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/jsondocument"
)

const CellLimit = 1000000
const ColumnLimit = 4096

// Series preserves native series identity, ordered columns, tag grouping and
// exact scalar JSON tokens. Distinct statements/series are never merged.
type Series struct {
	Name    string              `json:"name,omitempty"`
	Tags    map[string]string   `json:"tags,omitempty"`
	Columns []string            `json:"columns"`
	Values  [][]json.RawMessage `json:"values,omitempty"`
	Partial bool                `json:"partial,omitempty"`
}
type Statement struct {
	ID       *int              `json:"statement_id,omitempty"`
	Error    string            `json:"error,omitempty"`
	Series   []Series          `json:"series,omitempty"`
	Messages []json.RawMessage `json:"messages,omitempty"`
}
type InfluxQLResult struct {
	Statements []Statement `json:"results"`
	Error      string      `json:"error,omitempty"`
}

// QueryError reports native statement failures without discarding successful
// statements. Details live in the original response, never in automatic logs.
type QueryError struct{ Failures int }

func (e *QueryError) Error() string {
	return fmt.Sprintf("InfluxDB returned %d query errors; inspect original receipt", e.Failures)
}

func validText(s string) bool {
	return utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}
func validQuery(q string) bool {
	return q != "" && len(q) <= RequestLimit && utf8.ValidString(q) && !strings.ContainsRune(q, 0)
}

func decodeInfluxQL(body []byte) (InfluxQLResult, error) {
	var result InfluxQLResult
	if jsondocument.Decode(body, &result, ResponseLimit) != nil || result.Statements == nil && result.Error == "" {
		return result, ErrProtocol
	}
	if len(result.Statements) > ColumnLimit {
		return result, ErrBounds
	}
	rows, cells, failures := 0, 0, 0
	if result.Error != "" {
		failures++
	}
	ids := map[int]bool{}
	for _, statement := range result.Statements {
		if statement.ID != nil {
			if *statement.ID < 0 || ids[*statement.ID] {
				return result, ErrProtocol
			}
			ids[*statement.ID] = true
		}
		if statement.Error != "" {
			failures++
		}
		if len(statement.Series) > RowLimit {
			return result, ErrBounds
		}
		for _, series := range statement.Series {
			if series.Name != "" && !validIdentity(series.Name) || len(series.Columns) == 0 {
				return result, ErrProtocol
			}
			if len(series.Columns) > ColumnLimit || len(series.Tags) > ColumnLimit {
				return result, ErrBounds
			}
			for _, col := range series.Columns {
				if !validIdentity(col) {
					return result, ErrProtocol
				}
			}
			for name, value := range series.Tags {
				if !validIdentity(name) || !utf8.ValidString(value) {
					return result, ErrProtocol
				}
			}
			if series.Partial {
				return result, ErrProtocol
			}
			for _, row := range series.Values {
				rows++
				cells += len(row)
				if rows > RowLimit || cells > CellLimit {
					return result, ErrBounds
				}
				if len(row) != len(series.Columns) {
					return result, ErrProtocol
				}
				for _, value := range row {
					trimmed := bytes.TrimSpace(value)
					if len(trimmed) == 0 || trimmed[0] == '[' || trimmed[0] == '{' {
						return result, ErrProtocol
					}
				}
			}
		}
	}
	if failures > 0 {
		return result, &QueryError{Failures: failures}
	}
	return result, nil
}

// InfluxQL sends the original query unchanged, including any mutations or
// multiple statements, using the native POST route. There is no SQL rewriting,
// implicit database selection, retry, error suppression or numeric coercion.
func (c *Client) InfluxQL(ctx context.Context, database, query string) (InfluxQLResult, Receipt, error) {
	return c.influxQL(ctx, database, query, false)
}

// Generated data reads require nanosecond precision independently of editor settings.
func (c *Client) influxQL(ctx context.Context, database, query string, nanoseconds bool) (InfluxQLResult, Receipt, error) {
	if !c.request.TryLock() {
		return InfluxQLResult{}, Receipt{}, ErrBusy
	}
	defer c.request.Unlock()
	if database != "" && !validIdentity(database) || !validQuery(query) {
		return InfluxQLResult{}, Receipt{}, ErrInvalid
	}
	form := url.Values{"q": {query}}
	if database != "" {
		form.Set("db", database)
	}
	path := "/query"
	params, _ := url.ParseQuery(c.config.URLParams)
	if nanoseconds {
		params.Set("epoch", "ns")
	}
	if len(params) != 0 {
		path += "?" + params.Encode()
	}
	receipt, err := c.read(ctx, "POST", path, []byte(form.Encode()), "application/x-www-form-urlencoded", "application/json")
	if err != nil {
		return InfluxQLResult{}, receipt, err
	}
	result, err := decodeInfluxQL(receipt.Body)
	return result, receipt, c.decoded(err)
}
