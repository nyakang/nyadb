package influxdb

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// FluxCell preserves the original CSV field as well as the effective value
// after native default/null semantics. Values never pass through float64.
type FluxCell struct {
	Raw, Value string
	Null       bool
}
type FluxTable struct {
	Columns, Types, Defaults []string
	Group                    []bool
	Rows                     [][]FluxCell
}
type FluxFailure struct{ Message, Reference string }
type FluxResult struct {
	Tables   []FluxTable
	Failures []FluxFailure
}

func validFluxValue(kind, value string) bool {
	switch kind {
	case "string":
		return true
	case "boolean":
		return value == "true" || value == "false"
	case "long", "duration":
		_, err := strconv.ParseInt(value, 10, 64)
		return err == nil
	case "unsignedLong":
		_, err := strconv.ParseUint(value, 10, 64)
		return err == nil
	case "double":
		_, err := strconv.ParseFloat(value, 64)
		return err == nil
	case "dateTime:RFC3339", "dateTime:RFC3339Nano":
		_, err := time.Parse(time.RFC3339Nano, value)
		return err == nil
	case "base64Binary":
		_, err := base64.StdEncoding.DecodeString(value)
		return err == nil
	default:
		return false
	}
}

func decodeFlux(body []byte) (FluxResult, error) {
	result := FluxResult{}
	if !utf8.Valid(body) {
		return result, ErrProtocol
	}
	reader := csv.NewReader(bytes.NewReader(body))
	reader.FieldsPerRecord = -1
	var types, defaults []string
	var group []bool
	var header []string
	index, rows, cells := -1, 0, 0
	errorHeader := false
	seenAnnotations := map[string]bool{}
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(record) < 2 {
			return result, ErrProtocol
		}
		if len(record)-1 > ColumnLimit {
			return result, ErrBounds
		}
		if strings.HasPrefix(record[0], "#") {
			key := record[0]
			// Every new annotation block starts with datatype. The previous table is
			// kept intact, including repeated headers with different data types.
			if key == "#datatype" {
				types, defaults, group, header = nil, nil, nil, nil
				seenAnnotations = map[string]bool{}
				index = -1
				errorHeader = false
			}
			if seenAnnotations[key] {
				return result, ErrProtocol
			}
			seenAnnotations[key] = true
			switch key {
			case "#datatype":
				types = append([]string(nil), record[1:]...)
			case "#default":
				defaults = append([]string(nil), record[1:]...)
			case "#group":
				group = make([]bool, len(record)-1)
				for i, v := range record[1:] {
					if v != "true" && v != "false" {
						return result, ErrProtocol
					}
					group[i] = v == "true"
				}
			default:
				return result, ErrProtocol
			}
			continue
		}
		if record[0] != "" {
			return result, ErrProtocol
		}
		if len(record) == 3 && record[1] == "error" && record[2] == "reference" {
			errorHeader = true
			index = -1
			continue
		}
		if errorHeader {
			if len(record) != 3 || record[1] == "" {
				return result, ErrProtocol
			}
			result.Failures = append(result.Failures, FluxFailure{Message: record[1], Reference: record[2]})
			if len(result.Failures) > ColumnLimit {
				return result, ErrBounds
			}
			continue
		}
		if header == nil {
			header = append([]string(nil), record[1:]...)
			if len(types) != len(header) || len(defaults) != len(header) || len(group) != len(header) {
				return result, ErrProtocol
			}
			names := map[string]bool{}
			for i, name := range header {
				if !validIdentity(name) || names[name] {
					return result, ErrProtocol
				}
				names[name] = true
				// Validate type even when the table contains only NULL values.
				switch types[i] {
				case "string", "boolean", "long", "duration", "unsignedLong", "double", "dateTime:RFC3339", "dateTime:RFC3339Nano", "base64Binary":
				default:
					return result, ErrProtocol
				}
			}
			result.Tables = append(result.Tables, FluxTable{Columns: header, Types: types, Defaults: defaults, Group: group})
			index = len(result.Tables) - 1
			if len(result.Tables) > RowLimit {
				return result, ErrBounds
			}
			continue
		}
		if slices.Equal(record[1:], header) {
			result.Tables = append(result.Tables, FluxTable{Columns: header, Types: types, Defaults: defaults, Group: group})
			index = len(result.Tables) - 1
			if len(result.Tables) > RowLimit {
				return result, ErrBounds
			}
			continue
		}
		if index < 0 || len(record) != len(header)+1 {
			return result, ErrProtocol
		}
		rows++
		cells += len(header)
		if rows > RowLimit || cells > CellLimit {
			return result, ErrBounds
		}
		row := make([]FluxCell, len(header))
		for i, raw := range record[1:] {
			value := raw
			if value == "" {
				value = defaults[i]
			}
			row[i] = FluxCell{Raw: raw, Value: value, Null: value == ""}
			if !row[i].Null && !validFluxValue(types[i], value) {
				return result, ErrProtocol
			}
		}
		previous := result.Tables[index].Rows
		if len(previous) > 0 {
			for i, name := range header {
				if (name == "result" || name == "table") && row[i] != previous[len(previous)-1][i] {
					result.Tables = append(result.Tables, FluxTable{Columns: header, Types: types, Defaults: defaults, Group: group})
					index = len(result.Tables) - 1
					if len(result.Tables) > RowLimit {
						return result, ErrBounds
					}
					break
				}
			}
		}
		result.Tables[index].Rows = append(result.Tables[index].Rows, row)
	}
	if len(result.Failures) > 0 {
		return result, &QueryError{Failures: len(result.Failures)}
	}
	if len(types) > 0 && header == nil {
		return result, ErrProtocol
	}
	return result, nil
}

// Flux requests explicit native annotations so repeated tables, NULL/defaults
// and value types remain distinguishable. The caller selects the language;
// pipe tokens and SQL keywords never decide how a request is executed.
func (c *Client) Flux(ctx context.Context, query string) (FluxResult, Receipt, error) {
	if !c.request.TryLock() {
		return FluxResult{}, Receipt{}, ErrBusy
	}
	defer c.request.Unlock()
	if c.config.Version != 2 || !validQuery(query) {
		return FluxResult{}, Receipt{}, ErrInvalid
	}
	body, _ := json.Marshal(struct {
		Query   string `json:"query"`
		Type    string `json:"type"`
		Dialect any    `json:"dialect"`
	}{query, "flux", struct {
		Header         bool     `json:"header"`
		Delimiter      string   `json:"delimiter"`
		Annotations    []string `json:"annotations"`
		DateTimeFormat string   `json:"dateTimeFormat"`
	}{true, ",", []string{"datatype", "group", "default"}, "RFC3339Nano"}})
	params, _ := url.ParseQuery(c.config.URLParams)
	params.Set("org", c.config.Organization)
	receipt, err := c.read(ctx, "POST", "/api/v2/query?"+params.Encode(), body, "application/json", "text/csv")
	if err != nil {
		return FluxResult{}, receipt, err
	}
	result, err := decodeFlux(receipt.Body)
	return result, receipt, c.decoded(err)
}
