package dynamodb

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

type expressionCompiler struct {
	names  map[string]string
	values map[string]any
	count  int
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
func (e *expressionCompiler) path(field string) (string, error) {
	parts := strings.Split(field, ".")
	if len(parts) > 32 {
		return "", ErrInvalid
	}
	tokens := make([]string, len(parts))
	for i, part := range parts {
		part = strings.TrimSpace(part)
		if !attributeName(part) {
			return "", ErrInvalid
		}
		token := "#n" + strconv.Itoa(len(e.names))
		e.names[token] = part
		tokens[i] = token
	}
	return strings.Join(tokens, "."), nil
}
func (e *expressionCompiler) value(value any) (string, error) {
	native, err := documentValue(value, 0)
	if err != nil {
		return "", err
	}
	token := ":v" + strconv.Itoa(len(e.values))
	e.values[token] = native
	return token, nil
}
func operators(value any) (map[string]any, bool) {
	m, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	for k := range m {
		switch k {
		case "$eq", "$ne", "$gt", "$gte", "$lt", "$lte", "$contains", "$notContains", "$beginsWith", "$exists", "$between", "$in", "$regex", "$options", "$not":
			return m, true
		}
	}
	return nil, false
}
func (e *expressionCompiler) field(field string, value any) (string, error) {
	path, err := e.path(field)
	if err != nil {
		return "", err
	}
	ops, ok := operators(value)
	if !ok {
		token, err := e.value(value)
		return path + " = " + token, err
	}
	var terms []string
	for _, op := range keys(ops) {
		value := ops[op]
		switch op {
		case "$options":
			if value != "" {
				return "", ErrInvalid
			}
			continue
		case "$exists":
			b, ok := value.(bool)
			if !ok {
				return "", ErrInvalid
			}
			f := "attribute_not_exists"
			if b {
				f = "attribute_exists"
			}
			terms = append(terms, f+"("+path+")")
		case "$between", "$in":
			list, ok := value.([]any)
			if !ok || len(list) == 0 || len(list) > 100 || op == "$between" && len(list) != 2 {
				return "", ErrInvalid
			}
			tokens := make([]string, len(list))
			for i, v := range list {
				token, err := e.value(v)
				if err != nil {
					return "", err
				}
				tokens[i] = token
			}
			if op == "$between" {
				terms = append(terms, path+" BETWEEN "+tokens[0]+" AND "+tokens[1])
			} else {
				terms = append(terms, path+" IN ("+strings.Join(tokens, ", ")+")")
			}
		case "$not":
			m, ok := value.(map[string]any)
			if !ok || len(m) != 1 {
				return "", ErrInvalid
			}
			literal, ok := m["$regex"].(string)
			if !ok {
				return "", ErrInvalid
			}
			token, err := e.value(literal)
			if err != nil {
				return "", err
			}
			terms = append(terms, "NOT contains("+path+", "+token+")")
		default:
			if op == "$regex" {
				if _, ok := value.(string); !ok {
					return "", ErrInvalid
				}
			}
			token, err := e.value(value)
			if err != nil {
				return "", err
			}
			if symbol := map[string]string{"$eq": "=", "$ne": "<>", "$gt": ">", "$gte": ">=", "$lt": "<", "$lte": "<="}[op]; symbol != "" {
				terms = append(terms, path+" "+symbol+" "+token)
			} else {
				switch op {
				case "$contains", "$regex":
					terms = append(terms, "contains("+path+", "+token+")")
				case "$notContains":
					terms = append(terms, "NOT contains("+path+", "+token+")")
				case "$beginsWith":
					terms = append(terms, "begins_with("+path+", "+token+")")
				default:
					return "", ErrInvalid
				}
			}
		}
	}
	if len(terms) == 0 {
		return "", ErrInvalid
	}
	return strings.Join(terms, " AND "), nil
}

type expressionClause struct {
	text       string
	precedence int
}

func joinClauses(clauses []expressionClause, operator string, precedence int) expressionClause {
	if len(clauses) == 1 {
		return clauses[0]
	}
	terms := make([]string, len(clauses))
	for i, c := range clauses {
		terms[i] = c.text
		if c.precedence < precedence {
			terms[i] = "(" + c.text + ")"
		}
	}
	return expressionClause{strings.Join(terms, operator), precedence}
}
func (e *expressionCompiler) condition(value any, depth int) (string, error) {
	c, err := e.clause(value, depth)
	return c.text, err
}
func (e *expressionCompiler) clause(value any, depth int) (expressionClause, error) {
	m, ok := value.(map[string]any)
	if !ok || depth > 32 {
		return expressionClause{}, ErrInvalid
	}
	e.count++
	if e.count > 1000 {
		return expressionClause{}, ErrBounds
	}
	var clauses []expressionClause
	for _, field := range keys(m) {
		v := m[field]
		if field == "$index" {
			continue
		}
		if field == "$and" || field == "$or" {
			list, ok := v.([]any)
			if !ok {
				return expressionClause{}, ErrInvalid
			}
			if len(list) == 0 {
				continue
			}
			var nested []expressionClause
			for _, entry := range list {
				part, err := e.clause(entry, depth+1)
				if err != nil {
					return expressionClause{}, err
				}
				nested = append(nested, part)
			}
			op, precedence := " AND ", 2
			if field == "$or" {
				op, precedence = " OR ", 1
			}
			clauses = append(clauses, joinClauses(nested, op, precedence))
		} else {
			if strings.HasPrefix(field, "$") {
				return expressionClause{}, ErrInvalid
			}
			part, err := e.field(field, v)
			if err != nil {
				return expressionClause{}, err
			}
			precedence := 3
			if ops, ok := operators(v); ok && len(ops) > 1 {
				precedence = 2
			}
			clauses = append(clauses, expressionClause{part, precedence})
		}
	}
	if len(clauses) == 0 {
		return expressionClause{}, ErrInvalid
	}
	return joinClauses(clauses, " AND ", 2), nil
}
func flattenFilter(m map[string]any, depth int) ([]map[string]any, error) {
	if depth > 32 {
		return nil, ErrInvalid
	}
	if _, ok := m["$or"]; ok {
		return []map[string]any{m}, nil
	}
	out := []map[string]any{}
	for _, k := range keys(m) {
		if k == "$index" {
			continue
		}
		if k == "$and" {
			list, ok := m[k].([]any)
			if !ok {
				return nil, ErrInvalid
			}
			for _, v := range list {
				nested, ok := v.(map[string]any)
				if !ok {
					return nil, ErrInvalid
				}
				terms, err := flattenFilter(nested, depth+1)
				if err != nil {
					return nil, err
				}
				out = append(out, terms...)
			}
		} else {
			out = append(out, map[string]any{k: m[k]})
		}
		if len(out) > 1000 {
			return nil, ErrBounds
		}
	}
	return out, nil
}
func sortCondition(v any) bool {
	ops, ok := operators(v)
	if !ok {
		return true
	}
	if len(ops) != 1 {
		return false
	}
	for k := range ops {
		switch k {
		case "$eq", "$gt", "$gte", "$lt", "$lte", "$between", "$beginsWith":
			return true
		}
	}
	return false
}
func equalCondition(v any) bool {
	ops, ok := operators(v)
	if !ok {
		return true
	}
	_, equal := ops["$eq"]
	return equal && len(ops) == 1
}

// CompileRead translates DBX document filters into native Query when a selected
// partition-key equality is available, otherwise Scan. Sort is native key sort.
// $regex/$not.$regex are DBX literal-contains aliases, not regular expressions.
// Nonempty regex options are rejected because native contains is case-sensitive.
func CompileRead(table Table, filter, sortJSON []byte) (Request, error) {
	if !validTableName(table.Name) {
		return Request{}, ErrInvalid
	}
	m := map[string]any{}
	if len(filter) > 0 {
		if decodeNativeJSON(filter, &m, DocumentLimit) != nil || m == nil {
			return Request{}, ErrInvalid
		}
	}
	partition, sortKey := table.PartitionKey, table.SortKey
	index := ""
	if value, exists := m["$index"]; exists {
		var ok bool
		index, ok = value.(string)
		if !ok || !validTableName(index) {
			return Request{}, ErrInvalid
		}
		found := false
		for _, i := range table.Indexes {
			if i.Name == index {
				partition, sortKey = i.PartitionKey, i.SortKey
				found = true
				break
			}
		}
		if !found {
			return Request{}, ErrInvalid
		}
	}
	terms, err := flattenFilter(m, 0)
	if err != nil {
		return Request{}, err
	}
	var keyTerms []map[string]any
	for i, term := range terms {
		v, ok := term[partition.Name]
		if ok && len(term) == 1 && equalCondition(v) {
			keyTerms = append(keyTerms, term)
			terms = append(terms[:i], terms[i+1:]...)
			break
		}
	}
	if len(keyTerms) > 0 && sortKey != nil {
		for i, term := range terms {
			v, ok := term[sortKey.Name]
			if ok && len(term) == 1 && sortCondition(v) {
				keyTerms = append(keyTerms, term)
				terms = append(terms[:i], terms[i+1:]...)
				break
			}
		}
	}
	e := expressionCompiler{names: map[string]string{}, values: map[string]any{}}
	body := map[string]any{"TableName": table.Name}
	if index != "" {
		body["IndexName"] = index
	}
	op := "Scan"
	if len(keyTerms) > 0 {
		op = "Query"
		var conditions []string
		for _, term := range keyTerms {
			for field, value := range term {
				part, err := e.field(field, value)
				if err != nil {
					return Request{}, err
				}
				conditions = append(conditions, part)
			}
		}
		body["KeyConditionExpression"] = strings.Join(conditions, " AND ")
	}
	if len(terms) > 0 {
		parts := make([]any, len(terms))
		for i, t := range terms {
			parts[i] = t
		}
		condition, err := e.condition(map[string]any{"$and": parts}, 0)
		if err != nil {
			return Request{}, err
		}
		body["FilterExpression"] = condition
	}
	if len(sortJSON) > 0 {
		var sortValues map[string]json.Number
		if decodeNativeJSON(sortJSON, &sortValues, DocumentLimit) != nil || sortValues == nil || len(sortValues) > 1 {
			return Request{}, ErrInvalid
		}
		for field, direction := range sortValues {
			if op != "Query" || sortKey == nil || field != sortKey.Name || (direction != "1" && direction != "-1") {
				return Request{}, ErrInvalid
			}
			body["ScanIndexForward"] = direction == "1"
		}
	}
	if len(e.names) > 0 {
		body["ExpressionAttributeNames"] = e.names
	}
	if len(e.values) > 0 {
		body["ExpressionAttributeValues"] = e.values
	}
	raw, err := json.Marshal(body)
	if err != nil || len(raw) > RequestLimit {
		return Request{}, ErrBounds
	}
	return Request{Operation: op, Body: raw}, nil
}
