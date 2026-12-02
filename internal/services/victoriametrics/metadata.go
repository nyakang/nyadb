package victoriametrics

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

func MetricSelector(name string) (string, error) {
	if name == "" || len(name) > 4096 || !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
		return "", ErrInvalid
	}
	return "{__name__=" + strconv.Quote(name) + "}", nil
}
func (c *Client) MetricRangeQuery(name string) (string, error) {
	s, e := MetricSelector(name)
	if e != nil {
		return "", e
	}
	return s + "[" + c.config.Lookback + "]", nil
}
func (c *Client) Metrics(ctx context.Context) ([]string, Receipt, error) {
	r, e := c.read(ctx, "/api/v1/label/__name__/values", url.Values{"start": {"-" + c.config.Lookback}})
	if e != nil {
		return nil, r, e
	}
	var names []string
	if e = decodeData(r, &names); e != nil {
		return nil, r, e
	}
	for _, n := range names {
		if _, e = MetricSelector(n); e != nil {
			return nil, r, ErrProtocol
		}
	}
	slices.Sort(names)
	return slices.Compact(names), r, nil
}
func (c *Client) Series(ctx context.Context, name string) ([]map[string]string, Receipt, error) {
	selector, e := MetricSelector(name)
	if e != nil {
		return nil, Receipt{}, e
	}
	r, e := c.read(ctx, "/api/v1/series", url.Values{"match[]": {selector}, "start": {"-" + c.config.Lookback}})
	if e != nil {
		return nil, r, e
	}
	var series []map[string]string
	e = decodeData(r, &series)
	if e != nil {
		return nil, r, e
	}
	for _, s := range series {
		if s["__name__"] != name {
			return nil, r, ErrProtocol
		}
	}
	return series, r, nil
}

// SeriesCount counts distinct label sets, never samples or table rows.
type SeriesCount struct {
	Name  string
	Count json.Number
}

func (c *Client) SeriesCounts(ctx context.Context) ([]SeriesCount, Receipt, error) {
	r, e := c.read(ctx, "/api/v1/status/tsdb", url.Values{"topN": {"100000"}})
	if e != nil {
		return nil, r, e
	}
	var data struct {
		Metrics []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
		} `json:"seriesCountByMetricName"`
	}
	if e = decodeData(r, &data); e != nil {
		return nil, r, e
	}
	out := make([]SeriesCount, 0, len(data.Metrics))
	seen := map[string]bool{}
	for _, item := range data.Metrics {
		var value string
		if decode(item.Value, &value) != nil {
			var n json.Number
			if decode(item.Value, &n) != nil {
				return nil, r, ErrProtocol
			}
			value = string(n)
		}
		count, e := strconv.ParseUint(value, 10, 64)
		if e != nil || strconv.FormatUint(count, 10) != value || item.Name == "" || seen[item.Name] {
			return nil, r, ErrProtocol
		}
		seen[item.Name] = true
		out = append(out, SeriesCount{Name: item.Name, Count: json.Number(value)})
	}
	slices.SortFunc(out, func(a, b SeriesCount) int { return strings.Compare(a.Name, b.Name) })
	return out, r, nil
}
