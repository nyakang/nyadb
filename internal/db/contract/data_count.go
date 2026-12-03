package contract

import "slices"

// DataCountRequest identifies an independent count of a captured filter. It
// deliberately has no page offset, limit, cursor or ordering. Native providers
// normalize their selector in DataRuntime.CountRequest before publication.
type DataCountRequest struct {
	Object                                ObjectRef
	FilterColumn, FilterMode, FilterValue string
	Filters                               []DataFilterRule
	Condition                             *FilterExpression[DataFilterRule]
}

func (r DataCountRequest) Clone() DataCountRequest {
	r.Filters = slices.Clone(r.Filters)
	r.Condition = r.Condition.Clone(func(v DataFilterRule) DataFilterRule { return v })
	return r
}

// DataFilteredCount retains the exact request whose complete count was observed.
// It is not a snapshot of a data page, nor a count of subsequently changed rules.
type DataFilteredCount struct {
	Request DataCountRequest
	Count   DataCount
}
