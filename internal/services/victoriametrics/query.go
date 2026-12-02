package victoriametrics

import (
	"context"
	"encoding/json"
	"math/big"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Query contains one MetricsQL expression. It is never split as SQL. Time is
// an optional native decimal Unix timestamp retained without float conversion.
type Query struct{ Expression, Time string }
type Column struct{ Name, Kind string }
type Result struct {
	Type    string
	Columns []Column
	Rows    [][]any
}

func (c *Client) Query(ctx context.Context, q Query) (Result, Receipt, error) {
	if !utf8.ValidString(q.Expression) || strings.TrimSpace(q.Expression) == "" || strings.ContainsRune(q.Expression, 0) {
		return Result{}, Receipt{}, ErrInvalid
	}
	if len(q.Expression) > RequestLimit {
		return Result{}, Receipt{}, ErrBounds
	}
	fields := url.Values{"query": {q.Expression}}
	if q.Time != "" {
		if !validTimestamp(json.Number(q.Time)) {
			return Result{}, Receipt{}, ErrInvalid
		}
		fields.Set("time", q.Time)
	}
	r, e := c.read(ctx, "/api/v1/query", fields)
	if e != nil {
		return Result{}, r, e
	}
	result, e := Project(r)
	return result, r, e
}
func validTimestamp(n json.Number) bool {
	s := string(n)
	if s == "" || len(s) > 64 {
		return false
	}
	for i, r := range s {
		if !(r >= '0' && r <= '9' || r == '.' || r == '-' && i == 0) {
			return false
		}
	}
	_, ok := new(big.Rat).SetString(s)
	return ok && json.Valid([]byte(s))
}
func validSample(s string) bool {
	if s == "NaN" || s == "+Inf" || s == "-Inf" {
		return true
	}
	_, ok := new(big.Rat).SetString(s)
	return ok && len(s) <= 128
}
func sample(v json.RawMessage) (json.Number, string, error) {
	var a []json.RawMessage
	if decode(v, &a) != nil || len(a) != 2 {
		return "", "", ErrProtocol
	}
	var stamp json.Number
	var text string
	if decode(a[0], &stamp) != nil || !validTimestamp(stamp) || decode(a[1], &text) != nil {
		return "", "", ErrProtocol
	}
	return stamp, text, nil
}

// Project preserves native decimal timestamp tokens and sample strings. Missing
// labels remain nil; reserved labels never overwrite the synthetic columns.
func Project(r Receipt) (Result, error) {
	var data struct {
		Type   string          `json:"resultType"`
		Result json.RawMessage `json:"result"`
	}
	if e := decodeData(r, &data); e != nil {
		return Result{}, e
	}
	result := Result{Type: data.Type}
	if data.Type == "scalar" || data.Type == "string" {
		stamp, value, e := sample(data.Result)
		if e != nil {
			return Result{}, e
		}
		if data.Type == "scalar" && !validSample(value) {
			return Result{}, ErrProtocol
		}
		result.Columns = []Column{{"timestamp", "unix_seconds"}, {"value", data.Type}}
		result.Rows = [][]any{{stamp, value}}
		return result, nil
	}
	if data.Type != "vector" && data.Type != "matrix" {
		return Result{}, ErrProtocol
	}
	var series []struct {
		Metric map[string]string `json:"metric"`
		Value  json.RawMessage   `json:"value"`
		Values []json.RawMessage `json:"values"`
	}
	if e := decode(data.Result, &series); e != nil {
		return Result{}, e
	}
	if len(series) > 100000 {
		return Result{}, ErrBounds
	}
	labels := map[string]bool{}
	for _, s := range series {
		for k := range s.Metric {
			if k != "__name__" {
				labels[k] = true
			}
		}
	}
	if len(labels) > 1024 {
		return Result{}, ErrBounds
	}
	ordered := make([]string, 0, len(labels))
	for k := range labels {
		ordered = append(ordered, k)
	}
	slices.Sort(ordered)
	unique := func(preferred, fallback string) string {
		name := preferred
		if labels[name] {
			name = fallback
		}
		for i := 2; labels[name]; i++ {
			name = fallback + "_" + strconv.Itoa(i)
		}
		labels[name] = true
		return name
	}
	result.Columns = []Column{{unique("timestamp", "sample_timestamp"), "unix_seconds"}, {unique("value", "sample_value"), "sample_text"}, {unique("metric", "metric_name"), "metric_name"}}
	for _, label := range ordered {
		result.Columns = append(result.Columns, Column{label, "label"})
	}
	for _, s := range series {
		samples := s.Values
		if data.Type == "vector" {
			if len(s.Value) == 0 || len(s.Values) > 0 {
				return Result{}, ErrProtocol
			}
			samples = []json.RawMessage{s.Value}
		} else if len(s.Value) > 0 {
			return Result{}, ErrProtocol
		}
		if len(result.Rows)+len(samples) > 100000 {
			return Result{}, ErrBounds
		}
		for _, v := range samples {
			stamp, value, e := sample(v)
			if e != nil || !validSample(value) {
				return Result{}, ErrProtocol
			}
			row := []any{stamp, value, nil}
			if name, ok := s.Metric["__name__"]; ok {
				row[2] = name
			}
			for _, label := range ordered {
				if value, ok := s.Metric[label]; ok {
					row = append(row, value)
				} else {
					row = append(row, nil)
				}
			}
			result.Rows = append(result.Rows, row)
		}
	}
	return result, nil
}
