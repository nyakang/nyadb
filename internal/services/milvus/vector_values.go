package milvus

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"strconv"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func supportedVector(f Field) bool {
	if f.FunctionOutput {
		return false
	}
	switch f.Type {
	case "SparseFloatVector":
		return true
	case "BinaryVector":
		return f.Dimension > 0 && f.Dimension%8 == 0
	case "FloatVector", "Float16Vector", "BFloat16Vector", "Int8Vector":
		return f.Dimension > 0
	}
	return false
}

func vectorNumber(v any, bound float64) (float64, error) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, ErrInvalid
	}
	x, e := n.Float64()
	if e != nil || math.IsNaN(x) || math.IsInf(x, 0) || math.Abs(x) > bound {
		return 0, ErrInvalid
	}
	return x, nil
}

// Native half and binary vectors use little-endian bytes in canonical base64.
// Int8 observations also use base64, although native writes reject that form.
func vectorBytes(f Field, value string) ([]byte, error) {
	b, e := base64.StdEncoding.Strict().DecodeString(value)
	if e != nil || base64.StdEncoding.EncodeToString(b) != value {
		return nil, ErrInvalid
	}
	n := uint64(f.Dimension)
	switch f.Type {
	case "BinaryVector":
		n /= 8
	case "Float16Vector", "BFloat16Vector":
		n *= 2
	case "Int8Vector":
	default:
		return nil, contract.ErrUnsupported
	}
	if !supportedVector(f) || uint64(len(b)) != n {
		return nil, ErrInvalid
	}
	if f.Type == "Float16Vector" || f.Type == "BFloat16Vector" {
		mask := uint16(0x7c00)
		if f.Type == "BFloat16Vector" {
			mask = 0x7f80
		}
		for i := 0; i < len(b); i += 2 {
			if binary.LittleEndian.Uint16(b[i:])&mask == mask {
				return nil, ErrInvalid
			}
		}
	}
	return b, nil
}

func vectorInput(f Field, value any) (any, error) {
	if !supportedVector(f) {
		return nil, contract.ErrUnsupported
	}
	if f.Type == "SparseFloatVector" {
		values, ok := value.(map[string]any)
		if !ok || len(values) == 0 {
			return nil, ErrInvalid
		}
		nonzero := false
		for key, v := range values {
			index, e := strconv.ParseUint(key, 10, 32)
			if e != nil || index == math.MaxUint32 || strconv.FormatUint(index, 10) != key {
				return nil, ErrInvalid
			}
			x, e := vectorNumber(v, math.MaxFloat32)
			if e != nil || x < 0 {
				return nil, ErrInvalid
			}
			nonzero = nonzero || float32(x) != 0
		}
		if !nonzero {
			return nil, ErrInvalid
		}
		return values, nil
	}
	if text, ok := value.(string); ok {
		if f.Type == "Int8Vector" {
			return nil, ErrInvalid
		}
		if _, e := vectorBytes(f, text); e != nil {
			return nil, e
		}
		return text, nil
	}
	values, ok := value.([]any)
	n := uint64(f.Dimension)
	if f.Type == "BinaryVector" {
		n /= 8
	}
	if !ok || uint64(len(values)) != n {
		return nil, ErrInvalid
	}
	for _, v := range values {
		if f.Type == "Int8Vector" || f.Type == "BinaryVector" {
			number, ok := v.(json.Number)
			if !ok {
				return nil, ErrInvalid
			}
			x, e := number.Int64()
			if e != nil || f.Type == "Int8Vector" && (x < -128 || x > 127) || f.Type == "BinaryVector" && (x < 0 || x > 255) {
				return nil, ErrInvalid
			}
			continue
		}
		bound := float64(math.MaxFloat32)
		if f.Type == "Float16Vector" {
			bound = 65504
		} else if f.Type == "BFloat16Vector" {
			bound = float64(math.Float32frombits(0x7f7f0000))
		}
		if _, e := vectorNumber(v, bound); e != nil {
			return nil, e
		}
	}
	return values, nil
}

func vectorObservationInput(f Field, value any) (any, error) {
	if text, ok := value.(string); ok && f.Type == "Int8Vector" {
		b, e := vectorBytes(f, text)
		if e != nil {
			return nil, e
		}
		values := make([]any, len(b))
		for i, v := range b {
			values[i] = json.Number(strconv.FormatInt(int64(int8(v)), 10))
		}
		return values, nil
	}
	return vectorInput(f, value)
}

func halfFloat(bits uint16) float64 {
	exponent, fraction := int(bits>>10)&31, int(bits&1023)
	x := math.Ldexp(float64(fraction), -24)
	if exponent != 0 {
		x = math.Ldexp(1+float64(fraction)/1024, exponent-15)
	}
	if bits&0x8000 != 0 {
		x = -x
	}
	return x
}

// Display vectors as JSON numbers/bytes, with the native receipt retained
// separately. Half values are exactly representable as Float32 numbers.
func vectorCell(f Field, value any) (contract.Cell, error) {
	input, e := vectorObservationInput(f, value)
	if e != nil {
		return contract.Cell{}, e
	}
	if text, ok := input.(string); ok {
		b, e := vectorBytes(f, text)
		if e != nil {
			return contract.Cell{}, e
		}
		values := []any{}
		for i := 0; i < len(b); i++ {
			x := float64(b[i])
			if f.Type == "Float16Vector" || f.Type == "BFloat16Vector" {
				bits := binary.LittleEndian.Uint16(b[i:])
				x = halfFloat(bits)
				if f.Type == "BFloat16Vector" {
					x = float64(math.Float32frombits(uint32(bits) << 16))
				}
				i++
			}
			values = append(values, json.Number(strconv.FormatFloat(x, 'g', -1, 32)))
		}
		input = values
	}
	return dataCell(input)
}
