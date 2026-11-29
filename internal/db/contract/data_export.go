package contract

import "slices"

// DataExportRequest is captured on the UI thread. Rows nil exports the complete
// filtered source; non-nil Rows exports exactly those original observations in
// order. Providers validate every original row in the same read snapshot and
// must reject missing/changed rows. Export limits are independent of editing.
// SQL asks the provider to serialize from metadata in that same snapshot.
type DataExportRequest struct {
	Object  ObjectRef
	Options DataOptions
	Fields  []string
	Rows    []*RowSnapshot
	SQL     bool
}

type DataExportRecord struct {
	Values []DataValue
	SQL    string
}

func (r DataExportRequest) Clone() DataExportRequest {
	r.Fields = slices.Clone(r.Fields)
	r.Options.Condition = r.Options.Condition.Clone(func(v DataFilterRule) DataFilterRule { return v })
	r.Options.Filters = slices.Clone(r.Options.Filters)
	r.Options.Sorts = slices.Clone(r.Options.Sorts)
	if r.Options.After != nil {
		c := *r.Options.After
		c.Columns = slices.Clone(c.Columns)
		c.Descending = slices.Clone(c.Descending)
		c.Values = slices.Clone(c.Values)
		for i := range c.Values {
			c.Values[i] = slices.Clone(c.Values[i])
		}
		r.Options.After = &c
	}
	r.Rows = slices.Clone(r.Rows)
	for i, row := range r.Rows {
		if row != nil {
			r.Rows[i] = CloneDataMutationSnapshot(DataMutationSnapshot{Edits: []DataEdit{{Original: row}}}).Edits[0].Original
		}
	}
	return r
}
