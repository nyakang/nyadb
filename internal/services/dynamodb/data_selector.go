package dynamodb

import (
	"encoding/json"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type dataSelection struct{ Filter, Sort json.RawMessage }

func parseDataSelection(raw string) (dataSelection, error) {
	s := dataSelection{Filter: json.RawMessage(`{}`), Sort: json.RawMessage(`{}`)}
	if strings.TrimSpace(raw) == "" {
		return s, nil
	}
	var v map[string]json.RawMessage
	if decodeNativeJSON([]byte(raw), &v, 64<<10) != nil || v == nil {
		return s, ErrInvalid
	}
	for k, r := range v {
		var object map[string]json.RawMessage
		if decodeNativeJSON(r, &object, 64<<10) != nil || object == nil {
			return s, ErrInvalid
		}
		switch k {
		case "filter":
			s.Filter = r
		case "sort":
			s.Sort = r
		default:
			return s, contract.ErrUnsupported
		}
	}
	return s, nil
}
func validateDataSelection(raw string) error { _, e := parseDataSelection(raw); return e }
func selectionOptions(o contract.DataOptions) (dataSelection, error) {
	if o.UseKeyset || o.Condition != nil || len(o.Filters) != 0 || len(o.Sorts) != 0 || o.SortColumn != "" || o.SortDescending {
		return dataSelection{}, contract.ErrUnsupported
	}
	if o.FilterColumn == "" && o.FilterMode == "" && o.FilterValue == "" {
		return parseDataSelection("")
	}
	if o.FilterColumn != "_dynamodb_request" || o.FilterMode != "dynamodb_native" {
		return dataSelection{}, contract.ErrUnsupported
	}
	return parseDataSelection(o.FilterValue)
}
