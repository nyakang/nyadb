package dynamodb

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const DocumentLimit = 1 << 20

// The item root counts as one of DynamoDB's 32 document levels.
const maxContainerDepth = 31
const typeTag = "$dbxDynamoDb"

var numberSyntax = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// numberIdentity validates DynamoDB's decimal domain without a floating-point
// conversion. Equivalent number spellings share an identity for keys and sets.
func numberIdentity(s string) (string, error) {
	if len(s) > 256 || !numberSyntax.MatchString(s) {
		return "", ErrInvalid
	}
	sign := ""
	if s[0] == '-' || s[0] == '+' {
		if s[0] == '-' {
			sign = "-"
		}
		s = s[1:]
	}
	exponent := 0
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		n, err := strconv.Atoi(s[i+1:])
		if err != nil || n < -10000 || n > 10000 {
			return "", ErrInvalid
		}
		exponent = n
		s = s[:i]
	}
	if i := strings.IndexByte(s, '.'); i >= 0 {
		exponent -= len(s) - i - 1
		s = s[:i] + s[i+1:]
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return "0", nil
	}
	trimmed := strings.TrimRight(s, "0")
	exponent += len(s) - len(trimmed)
	s = trimmed
	adjusted := exponent + len(s) - 1
	if len(s) > 38 || adjusted < -130 || adjusted > 125 {
		return "", ErrInvalid
	}
	return sign + s + "e" + strconv.Itoa(exponent), nil
}

func tagged(kind string, value any) map[string]any {
	return map[string]any{typeTag: map[string]any{"version": json.Number("1"), "type": kind, "value": value}}
}
func tagParts(m map[string]any) (string, any, bool) {
	if len(m) != 1 {
		return "", nil, false
	}
	t, ok := m[typeTag].(map[string]any)
	if !ok || len(t) != 3 || t["version"] != json.Number("1") {
		return "", nil, false
	}
	k, ok := t["type"].(string)
	v, exists := t["value"]
	return k, v, ok && exists
}
func binaryIdentity(v any) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", ErrInvalid
	}
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || base64.StdEncoding.EncodeToString(b) != s {
		return "", ErrInvalid
	}
	return s, nil
}
func plainNumber(s string) bool {
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && strconv.FormatInt(n, 10) == s {
		return n >= -9007199254740991 && n <= 9007199254740991
	}
	if !json.Valid([]byte(s)) {
		return false
	}
	id, err := numberIdentity(s)
	if err != nil {
		return false
	}
	coefficient := strings.Split(strings.TrimPrefix(id, "-"), "e")[0]
	if len(coefficient) > 15 {
		return false
	}
	n, err := strconv.ParseFloat(s, 64)
	return err == nil && !math.IsInf(n, 0) && strconv.FormatFloat(n, 'g', -1, 64) == s
}

func nativeMap(m map[string]any, depth int) (map[string]any, error) {
	if m == nil || depth > maxContainerDepth {
		return nil, ErrInvalid
	}
	out := make(map[string]any, len(m))
	for name, v := range m {
		if !attributeName(name) {
			return nil, ErrInvalid
		}
		x, err := nativeValue(v, depth)
		if err != nil {
			return nil, err
		}
		out[name] = x
	}
	return out, nil
}
func nativeValue(value any, depth int) (any, error) {
	m, ok := value.(map[string]any)
	if !ok || len(m) != 1 || depth > maxContainerDepth {
		return nil, ErrInvalid
	}
	for kind, v := range m {
		switch kind {
		case "S":
			s, ok := v.(string)
			if !ok {
				return nil, ErrInvalid
			}
			return s, nil
		case "N":
			s, ok := v.(string)
			if !ok {
				return nil, ErrInvalid
			}
			if _, err := numberIdentity(s); err != nil {
				return nil, err
			}
			if plainNumber(s) {
				return json.Number(s), nil
			}
			return tagged("number", s), nil
		case "B":
			s, err := binaryIdentity(v)
			if err != nil {
				return nil, err
			}
			return tagged("binary", s), nil
		case "BOOL":
			b, ok := v.(bool)
			if !ok {
				return nil, ErrInvalid
			}
			return b, nil
		case "NULL":
			if v != true {
				return nil, ErrInvalid
			}
			return nil, nil
		case "M":
			m, ok := v.(map[string]any)
			if !ok {
				return nil, ErrInvalid
			}
			out, err := nativeMap(m, depth+1)
			if err != nil {
				return nil, err
			}
			if _, _, collision := tagParts(out); collision {
				return tagged("map", out), nil
			}
			return out, nil
		case "L":
			list, ok := v.([]any)
			if !ok {
				return nil, ErrInvalid
			}
			out := make([]any, len(list))
			for i, v := range list {
				x, err := nativeValue(v, depth+1)
				if err != nil {
					return nil, err
				}
				out[i] = x
			}
			return out, nil
		case "SS", "NS", "BS":
			list, ok := v.([]any)
			if !ok || len(list) == 0 {
				return nil, ErrInvalid
			}
			seen := map[string]bool{}
			out := make([]any, len(list))
			for i, v := range list {
				s, ok := v.(string)
				if !ok {
					return nil, ErrInvalid
				}
				identity := s
				var err error
				if kind == "NS" {
					identity, err = numberIdentity(s)
				} else if kind == "BS" {
					identity, err = binaryIdentity(s)
				}
				if err != nil || seen[identity] {
					return nil, ErrInvalid
				}
				seen[identity] = true
				out[i] = s
			}
			return tagged(map[string]string{"SS": "stringSet", "NS": "numberSet", "BS": "binarySet"}[kind], out), nil
		}
	}
	return nil, ErrInvalid
}

func documentMap(m map[string]any, depth int) (map[string]any, error) {
	if m == nil || depth > maxContainerDepth {
		return nil, ErrInvalid
	}
	out := make(map[string]any, len(m))
	for name, v := range m {
		if !attributeName(name) {
			return nil, ErrInvalid
		}
		x, e := documentValue(v, depth)
		if e != nil {
			return nil, e
		}
		out[name] = x
	}
	return out, nil
}
func documentValue(v any, depth int) (any, error) {
	if depth > maxContainerDepth {
		return nil, ErrInvalid
	}
	switch x := v.(type) {
	case nil:
		return map[string]any{"NULL": true}, nil
	case bool:
		return map[string]any{"BOOL": x}, nil
	case string:
		return map[string]any{"S": x}, nil
	case json.Number:
		if _, err := numberIdentity(string(x)); err != nil {
			return nil, err
		}
		return map[string]any{"N": string(x)}, nil
	case []any:
		out := make([]any, len(x))
		for i, v := range x {
			n, e := documentValue(v, depth+1)
			if e != nil {
				return nil, e
			}
			out[i] = n
		}
		return map[string]any{"L": out}, nil
	case map[string]any:
		if kind, value, ok := tagParts(x); ok {
			if kind == "map" {
				m, ok := value.(map[string]any)
				if !ok {
					return nil, ErrInvalid
				}
				out, e := documentMap(m, depth+1)
				return map[string]any{"M": out}, e
			}
			native := map[string]string{"number": "N", "binary": "B", "stringSet": "SS", "numberSet": "NS", "binarySet": "BS"}[kind]
			if native == "" {
				return nil, ErrInvalid
			}
			out := map[string]any{native: value}
			if _, e := nativeValue(out, depth); e != nil {
				return nil, e
			}
			return out, nil
		}
		out, e := documentMap(x, depth+1)
		return map[string]any{"M": out}, e
	}
	return nil, ErrInvalid
}

func transformItem(raw []byte, toNative bool) (json.RawMessage, error) {
	var input map[string]any
	if decodeNativeJSON(raw, &input, DocumentLimit) != nil || input == nil {
		return nil, ErrInvalid
	}
	var output map[string]any
	var err error
	if toNative {
		output, err = documentMap(input, 0)
	} else {
		output, err = nativeMap(input, 0)
	}
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(output)
	if err != nil {
		return nil, ErrInvalid
	}
	if len(encoded) > DocumentLimit {
		return nil, ErrBounds
	}
	return encoded, nil
}

// ItemDocument and DocumentItem preserve every user attribute, including _id.
// Row identity is carried separately; these functions never inject or drop it.
// Native item size and expression semantics are still checked by the service.
func ItemDocument(native []byte) (json.RawMessage, error)   { return transformItem(native, false) }
func DocumentItem(document []byte) (json.RawMessage, error) { return transformItem(document, true) }

// ItemKey extracts an exact native typed key from a complete item. It is not an
// authorization token or a table-incarnation check; callers retain original scope.
func ItemKey(table Table, item []byte) (json.RawMessage, error) {
	var m map[string]any
	if decodeNativeJSON(item, &m, DocumentLimit) != nil || m == nil {
		return nil, ErrInvalid
	}
	keys := []Key{table.PartitionKey}
	if table.SortKey != nil {
		keys = append(keys, *table.SortKey)
	}
	if !validTableName(table.Name) || !attributeName(keys[0].Name) || (len(keys) == 2 && keys[0].Name == keys[1].Name) {
		return nil, ErrInvalid
	}
	out := map[string]any{}
	for i, key := range keys {
		v, ok := m[key.Name].(map[string]any)
		if !ok || len(v) != 1 {
			return nil, ErrInvalid
		}
		if _, e := nativeValue(v, 0); e != nil {
			return nil, e
		}
		s, ok := v[key.Type].(string)
		if !ok || (key.Type != "S" && key.Type != "N" && key.Type != "B") {
			return nil, ErrInvalid
		}
		limit := 2048
		if i == 1 {
			limit = 1024
		}
		size := len(s)
		if key.Type == "B" {
			b, _ := base64.StdEncoding.DecodeString(s)
			size = len(b)
		}
		if key.Type != "N" && (size == 0 || size > limit) {
			return nil, ErrInvalid
		}
		out[key.Name] = v
	}
	return json.Marshal(out)
}
