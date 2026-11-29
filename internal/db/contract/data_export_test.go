package contract

import "testing"

func TestDataExportRequestRetainsSelectionAndOriginalEvidence(t *testing.T) {
	fp := "original"
	r := DataExportRequest{Fields: []string{"raw"}, Options: DataOptions{Condition: AndFilters([]DataFilterRule{{Column: "id", Value: "1"}}), After: &DataCursor{Columns: []string{"id"}, Descending: []bool{false}, Values: [][]byte{{1}}}}, Rows: []*RowSnapshot{{ReadToken: "original read token", Columns: []string{"raw"}, Ref: RowRef{Columns: []string{"id"}, Values: [][]byte{{2}}, TypedValues: []Cell{{Kind: Binary, Bytes: []byte{3}}}}, Original: []Cell{{Kind: Binary, Bytes: []byte{4}}}, Fingerprints: []*string{&fp}}}}
	c := r.Clone()
	r.Fields[0] = "changed"
	r.Rows[0].ReadToken = "later token"
	r.Options.Condition.Children[0].Rule.Value = "9"
	r.Options.After.Values[0][0] = 9
	r.Options.After.Columns[0] = "changed"
	r.Options.After.Descending[0] = true
	r.Rows[0].Ref.Values[0][0] = 9
	r.Rows[0].Ref.TypedValues[0].Bytes[0] = 9
	r.Rows[0].Original[0].Bytes[0] = 9
	fp = "changed"
	r.Rows[0].Columns[0] = "changed"
	if c.Rows[0].ReadToken != "original read token" || c.Fields[0] != "raw" || c.Options.Condition.Children[0].Rule.Value != "1" || c.Options.After.Values[0][0] != 1 || c.Options.After.Columns[0] != "id" || c.Options.After.Descending[0] || c.Rows[0].Ref.Values[0][0] != 2 || c.Rows[0].Ref.TypedValues[0].Bytes[0] != 3 || c.Rows[0].Original[0].Bytes[0] != 4 || *c.Rows[0].Fingerprints[0] != "original" || c.Rows[0].Columns[0] != "raw" {
		t.Fatal("export request aliases mutable state")
	}
	if (DataExportRequest{}).Clone().Rows != nil || (DataExportRequest{Rows: []*RowSnapshot{}}).Clone().Rows == nil {
		t.Fatal("empty selection became full export")
	}
}
