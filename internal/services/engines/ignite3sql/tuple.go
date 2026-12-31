package ignite3sql

import (
	"bytes"
	"database/sql/driver"
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	wire "github.com/yo000/ignite3-go-client/binary/v1"
)

// An argument is a triplet of type id, scale and data. Write full-width
// integers so both extremes survive the binary protocol's signed compression.
func parameters(args []driver.NamedValue) ([]byte, error) {
	// Four-byte offsets are valid even when a tuple could be compressed.
	data := make([]byte, 1+12*len(args))
	data[0] = 2
	start, pos := len(data), 1
	appendPart := func(part []byte) {
		data = append(data, part...)
		binary.LittleEndian.PutUint32(data[pos:], uint32(len(data)-start))
		pos += 4
	}
	for _, arg := range args {
		var typ byte
		var value []byte
		switch x := arg.Value.(type) {
		case nil:
			appendPart(nil)
			appendPart(nil)
			appendPart(nil)
			continue
		case int64:
			typ = 5
			value = binary.LittleEndian.AppendUint64(nil, uint64(x))
		case string:
			typ = 15
			value = []byte(x)
		case []byte:
			typ = 16
			value = x
		case bool:
			typ = 1
			value = []byte{0}
			if x {
				value[0] = 1
			}
		default:
			return nil, errUnsupported
		}
		if len(value) == 0 || value[0] == 0x80 && typ == 16 {
			value = append([]byte{0x80}, value...)
		}
		appendPart([]byte{typ})
		appendPart([]byte{0})
		appendPart(value)
	}
	return data, nil
}

func decodeRow(b []byte, cols []wire.ColumnMetadata, dest []driver.Value) error {
	if len(b) == 0 || len(cols) != len(dest) || b[0]&3 == 3 {
		return errProtocol
	}
	width := 1 << (b[0] & 3)
	base := 1 + len(cols)*width
	if base > len(b) {
		return errProtocol
	}
	prev := base
	for i, col := range cols {
		at := b[1+i*width:]
		end := base
		switch width {
		case 1:
			end += int(at[0])
		case 2:
			end += int(binary.LittleEndian.Uint16(at))
		case 4:
			end += int(binary.LittleEndian.Uint32(at))
		}
		if end < prev || end > len(b) || col.Type == nil {
			return errProtocol
		}
		v, err := decodeValue(col.Type.SQLTypeName, b[prev:end])
		if err != nil {
			return err
		}
		dest[i] = v
		prev = end
	}
	if prev != len(b) {
		return errProtocol
	}
	return nil
}

func decodeValue(typ string, b []byte) (driver.Value, error) {
	// Equal offsets mean NULL. Empty strings and byte arrays use an escape.
	if len(b) == 0 {
		return nil, nil
	}
	switch typ {
	case "BOOLEAN":
		if len(b) == 1 && b[0] <= 1 {
			return b[0] == 1, nil
		}
	case "TINYINT", "SMALLINT", "INT", "BIGINT":
		switch len(b) {
		case 1:
			return int64(int8(b[0])), nil
		case 2:
			return int64(int16(binary.LittleEndian.Uint16(b))), nil
		case 4:
			return int64(int32(binary.LittleEndian.Uint32(b))), nil
		case 8:
			return int64(binary.LittleEndian.Uint64(b)), nil
		}
	case "REAL", "DOUBLE":
		if len(b) == 4 {
			return float64(math.Float32frombits(binary.LittleEndian.Uint32(b))), nil
		}
		if len(b) == 8 && typ == "DOUBLE" {
			return math.Float64frombits(binary.LittleEndian.Uint64(b)), nil
		}
	case "VARCHAR", "VARBINARY":
		if b[0] == 0x80 {
			b = b[1:]
		}
		if typ == "VARBINARY" {
			return bytes.Clone(b), nil
		}
		if utf8.Valid(b) {
			return string(b), nil
		}
	case "DECIMAL":
		if len(b) < 3 || len(b) > 16386 {
			return nil, errProtocol
		}
		scale := int(int16(binary.LittleEndian.Uint16(b)))
		n := new(big.Int).SetBytes(b[2:])
		if b[2]&0x80 != 0 {
			n.Sub(n, new(big.Int).Lsh(big.NewInt(1), uint(len(b)-2)*8))
		}
		sign := ""
		if n.Sign() < 0 {
			sign = "-"
			n.Abs(n)
		}
		digits := n.String()
		if scale <= 0 {
			return sign + digits + strings.Repeat("0", -scale), nil
		}
		digits = strings.Repeat("0", max(0, scale+1-len(digits))) + digits
		split := len(digits) - scale
		return sign + digits[:split] + "." + digits[split:], nil
	case "DATE", "TIME", "DATETIME":
		return localDateTime(typ, b)
	case "TIMESTAMP":
		if len(b) != 8 && len(b) != 12 {
			return nil, errProtocol
		}
		var ns uint32
		if len(b) == 12 {
			ns = binary.LittleEndian.Uint32(b[8:])
			if ns >= 1e9 {
				return nil, errProtocol
			}
		}
		return time.Unix(int64(binary.LittleEndian.Uint64(b)), int64(ns)).UTC(), nil
	case "UUID":
		if len(b) == 16 {
			hi, lo := binary.LittleEndian.Uint64(b), binary.LittleEndian.Uint64(b[8:])
			return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", uint32(hi>>32), uint16(hi>>16), uint16(hi), uint16(lo>>48), lo&0xffffffffffff), nil
		}
	default:
		return nil, fmt.Errorf("%w: %s", errUnsupported, typ)
	}
	return nil, errProtocol
}

// Ignite encodes local dates and times without a time zone. Keep them as
// local strings so the workstation offset cannot change their meaning.
func localDateTime(typ string, b []byte) (string, error) {
	date := ""
	if typ != "TIME" {
		if len(b) < 3 {
			return "", errProtocol
		}
		n := int32(b[0]) | int32(b[1])<<8 | int32(int8(b[2]))<<16
		y, m, d := int(n>>9), time.Month(n>>5&15), int(n&31)
		day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		if day.Year() != y || day.Month() != m || day.Day() != d {
			return "", errProtocol
		}
		date = day.Format("2006-01-02")
		b = b[3:]
		if typ == "DATE" {
			if len(b) != 0 {
				return "", errProtocol
			}
			return date, nil
		}
		date += " "
	}
	if len(b) < 4 || len(b) > 6 {
		return "", errProtocol
	}
	var raw [8]byte
	copy(raw[:], b)
	value := binary.LittleEndian.Uint64(raw[:])
	bits := 10 * (len(b) - 3)
	ns := (value & ((1 << bits) - 1)) * []uint64{1e6, 1e3, 1}[len(b)-4]
	clock := value >> bits
	hour, minute, second := clock>>12, clock>>6&63, clock&63
	if hour >= 24 || minute >= 60 || second >= 60 || ns >= 1e9 {
		return "", errProtocol
	}
	return date + time.Date(1, 1, 1, int(hour), int(minute), int(second), int(ns), time.UTC).Format("15:04:05.999999999"), nil
}
