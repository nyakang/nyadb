package firebird

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/db/sqltext"
	"github.com/nyakang/nyadb/internal/services/connections"
)

var editNumber = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func editLiteral(c contract.StructureColumn, v contract.DataValue) (string, error) {
	if v.Default {
		return "DEFAULT", nil
	}
	if v.Null {
		if !c.Nullable {
			return "", connections.ErrInvalid
		}
		return "NULL", nil
	}
	if v.Kind != "" && v.Kind != c.ValueKind || v.Binary && c.ValueKind != contract.Binary {
		return "", connections.ErrInvalid
	}
	if len(v.Text)+len(v.Bytes) > contract.DataEditMaxBytes || !utf8.ValidString(v.Text) {
		return "", contract.ErrDataEditLimit
	}
	switch c.ValueKind {
	case contract.Binary:
		if v.Text != "" {
			return "", connections.ErrInvalid
		}
		if c.CharacterMaxLength != nil && int64(len(v.Bytes)) > *c.CharacterMaxLength {
			return "", contract.ErrDataEditLimit
		}
		return editBytes(v.Bytes, false, strings.HasPrefix(c.DataType, "BLOB")), nil
	case contract.Text:
		if v.Bytes != nil {
			return "", connections.ErrInvalid
		}
		if c.CharacterMaxLength != nil && int64(utf8.RuneCountInString(v.Text)) > *c.CharacterMaxLength {
			return "", contract.ErrDataEditLimit
		}
		return editBytes([]byte(v.Text), true, strings.HasPrefix(c.DataType, "BLOB")), nil
	case contract.Integer:
		n, ok := new(big.Int).SetString(v.Text, 10)
		bits := map[string]uint{"SMALLINT": 16, "INTEGER": 32, "BIGINT": 64, "INT128": 128}[c.DataType]
		if !ok || bits == 0 {
			return "", connections.ErrInvalid
		}
		bound := new(big.Int).Lsh(big.NewInt(1), bits-1)
		if n.Cmp(bound) >= 0 || n.Cmp(new(big.Int).Neg(bound)) < 0 {
			return "", connections.ErrInvalid
		}
		return n.String(), nil
	case contract.Decimal:
		if !editNumber.MatchString(v.Text) || len(v.Text) > 256 {
			return "", connections.ErrInvalid
		}
		typ := c.DataType
		if typ == "DECIMAL" || typ == "NUMERIC" {
			if c.NumericPrecision == nil || c.NumericScale == nil || *c.NumericPrecision < 1 || *c.NumericPrecision > 38 || *c.NumericScale < 0 || *c.NumericScale > *c.NumericPrecision {
				return "", contract.ErrUnsupported
			}
			if at := strings.IndexAny(v.Text, "eE"); at >= 0 {
				exp, e := strconv.Atoi(v.Text[at+1:])
				if e != nil || exp < -1000 || exp > 1000 {
					return "", connections.ErrInvalid
				}
			}
			n, ok := new(big.Rat).SetString(v.Text)
			if !ok {
				return "", connections.ErrInvalid
			}
			scaled := new(big.Rat).Mul(n, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(*c.NumericScale), nil)))
			if !scaled.IsInt() || new(big.Int).Abs(scaled.Num()).Cmp(new(big.Int).Exp(big.NewInt(10), big.NewInt(*c.NumericPrecision), nil)) >= 0 {
				return "", connections.ErrInvalid
			}
			typ += "(" + strconv.FormatInt(*c.NumericPrecision, 10) + "," + strconv.FormatInt(*c.NumericScale, 10) + ")"
		} else if typ == "DECFLOAT" {
			// Arbitrary DECFLOAT input rounding is not accepted by the initial editor.
			return "", contract.ErrUnsupported
		} else {
			return "", contract.ErrUnsupported
		}
		return "CAST(" + sqltext.Literal(v.Text) + " AS " + typ + ")", nil
	case contract.Floating:
		n, e := strconv.ParseFloat(v.Text, 64)
		if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return "", connections.ErrInvalid
		}
		typ := c.DataType
		if typ != "FLOAT" && typ != "REAL" && typ != "DOUBLE PRECISION" && typ != "DOUBLE" {
			return "", contract.ErrUnsupported
		}
		return "CAST(" + sqltext.Literal(v.Text) + " AS " + typ + ")", nil
	case contract.Boolean:
		if v.Text != "true" && v.Text != "false" {
			return "", connections.ErrInvalid
		}
		return strings.ToUpper(v.Text), nil
	case contract.DateTime:
		switch c.DataType {
		case "DATE", "TIME", "TIMESTAMP", "TIME WITH TIME ZONE", "TIMESTAMP WITH TIME ZONE":
		default:
			return "", contract.ErrUnsupported
		}
		if strings.ContainsRune(v.Text, 0) || len(v.Text) > 128 {
			return "", connections.ErrInvalid
		}
		return "CAST(" + sqltext.Literal(v.Text) + " AS " + c.DataType + ")", nil
	default:
		return "", contract.ErrUnsupported
	}
}
func editBytes(data []byte, text, blob bool) string {
	prefix := "X'"
	typ := "BLOB SUB_TYPE BINARY"
	if text {
		prefix = "_UTF8 X'"
		typ = "BLOB SUB_TYPE TEXT CHARACTER SET UTF8"
	}
	if !blob && len(data) <= 4096 {
		return prefix + hex.EncodeToString(data) + "'"
	}
	var parts []string
	for len(data) > 0 {
		n := min(len(data), 4096)
		if text {
			for !utf8.Valid(data[:n]) {
				n--
			}
		}
		parts = append(parts, "CAST("+prefix+hex.EncodeToString(data[:n])+"' AS "+typ+")")
		data = data[n:]
	}
	if len(parts) == 0 {
		return "CAST(" + prefix + "' AS " + typ + ")"
	}
	return strings.Join(parts, "||")
}
func (s *Session) metadataDigest(t *contract.TableStructure) string {
	raw, _ := json.Marshal(t)
	fp := sha256.Sum256(append([]byte(s.scope), raw...))
	return hex.EncodeToString(fp[:])
}
func (s *Session) originalWhere(t *contract.TableStructure, snapshot *contract.RowSnapshot) (string, error) {
	if snapshot == nil {
		return "", contract.ErrDataConflict
	}
	if snapshot.ReadToken != "" {
		return "", contract.ErrDataReadOnly
	}
	where, e := dataKeyWhere(t, snapshot.Ref)
	if e != nil {
		return "", e
	}
	return s.originalFingerprintWhere(t, snapshot, where)
}
func (s *Session) originalFingerprintWhere(t *contract.TableStructure, snapshot *contract.RowSnapshot, where string) (string, error) {
	if snapshot == nil || snapshot.Metadata != s.metadataDigest(t) || len(snapshot.Columns) != len(t.Columns) || len(snapshot.Fingerprints) != len(t.Columns) || snapshot.Mode != "values" && snapshot.Mode != "fingerprints" || snapshot.Mode == "values" && len(snapshot.Original) != len(t.Columns) {
		return "", contract.ErrDataConflict
	}
	for i, c := range t.Columns {
		if snapshot.Columns[i] != c.Name {
			return "", connections.ErrInvalid
		}
		fp := snapshot.Fingerprints[i]
		if snapshot.Mode == "values" {
			v := snapshot.Original[i]
			if v.Truncated || (v.Kind == contract.Null) != (fp == nil) || v.Kind != contract.Null && v.Kind != c.ValueKind {
				return "", connections.ErrInvalid
			}
			if fp != nil {
				raw := []byte(v.Text)
				if v.Kind == contract.Binary {
					raw = v.Bytes
				}
				if v.Kind == contract.Boolean {
					raw = []byte(strings.ToUpper(v.Text))
				}
				sum := sha256.Sum256(raw)
				if *fp != hex.EncodeToString(sum[:]) {
					return "", connections.ErrInvalid
				}
			}
		}
		if fp == nil {
			where += " AND " + quotedName(c.Name) + " IS NULL"
			continue
		}
		if len(*fp) != 64 || strings.ToLower(*fp) != *fp {
			return "", connections.ErrInvalid
		}
		if _, e := hex.DecodeString(*fp); e != nil {
			return "", connections.ErrInvalid
		}
		expression, e := dataBytes(c)
		if e != nil {
			return "", e
		}
		where += " AND CRYPT_HASH(" + expression + " USING SHA256)=X'" + *fp + "'"
	}
	return where, nil
}
func (s *Session) editStatement(t *contract.TableStructure, edit contract.DataEdit) (string, error) {
	if edit.GraphEndpoints != nil || edit.Kind != "insert" && edit.Kind != "update" && edit.Kind != "delete" || edit.Kind == "insert" && edit.Original != nil || edit.Kind == "delete" && len(edit.Values) > 0 {
		return "", connections.ErrInvalid
	}
	known := map[string]bool{}
	for _, c := range t.Columns {
		known[c.Name] = true
	}
	for name := range edit.Values {
		if !known[name] {
			return "", connections.ErrInvalid
		}
	}
	var names, values, assignments []string
	budget := 0
	for _, c := range t.Columns {
		v, ok := edit.Values[c.Name]
		if !ok {
			continue
		}
		if c.Generated {
			return "", contract.ErrUnsupported
		}
		budget += len(v.Text) + len(v.Bytes)
		if budget > contract.DataEditMaxBytes {
			return "", contract.ErrDataEditLimit
		}
		literal, e := editLiteral(c, v)
		if e != nil {
			return "", e
		}
		names = append(names, quotedName(c.Name))
		values = append(values, literal)
		assignments = append(assignments, quotedName(c.Name)+"="+literal)
	}
	if edit.Kind == "insert" {
		if len(names) == 0 {
			return "INSERT INTO " + quotedName(t.Name) + " DEFAULT VALUES", nil
		}
		return "INSERT INTO " + quotedName(t.Name) + "(" + strings.Join(names, ",") + ") VALUES(" + strings.Join(values, ",") + ")", nil
	}
	where, e := s.originalWhere(t, edit.Original)
	if e != nil {
		return "", e
	}
	if edit.Kind == "delete" {
		return "DELETE FROM " + quotedName(t.Name) + " WHERE " + where, nil
	}
	if len(assignments) == 0 {
		return "", connections.ErrInvalid
	}
	return "UPDATE " + quotedName(t.Name) + " SET " + strings.Join(assignments, ",") + " WHERE " + where, nil
}
