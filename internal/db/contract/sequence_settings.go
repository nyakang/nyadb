package contract

import "math/big"

// ParseSequenceSettings accepts canonical base-ten catalog integers. A wide
// sequence can have individual settings beyond int64 while retaining native
// values for the other fields. No input is rounded or copied into executable
// SQL before validation.
func ParseSequenceSettings(start, increment, min, max, cache string, wide bool) (*SequenceInfo, bool) {
	seq := &SequenceInfo{}
	fields := [...]struct {
		raw      string
		value    *int64
		overflow *string
	}{
		{start, &seq.Start, &seq.WideStart},
		{increment, &seq.Increment, &seq.WideIncrement},
		{min, &seq.Min, &seq.WideMin},
		{max, &seq.Max, &seq.WideMax},
		{cache, &seq.Cache, &seq.WideCache},
	}
	for _, field := range fields {
		if len(field.raw) > 40 {
			return nil, false
		}
		v, ok := new(big.Int).SetString(field.raw, 10)
		if !ok || v.String() != field.raw {
			return nil, false
		}
		if v.IsInt64() {
			*field.value = v.Int64()
		} else if wide {
			*field.overflow = field.raw
		} else {
			return nil, false
		}
	}
	return seq, true
}
