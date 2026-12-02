package milvus

import "github.com/nyakang/nyadb/internal/db/contract"

// Native 2.6.6 reads POINT EMPTY as POINT (NaN NaN), but rejects that
// observation as write input. Convert only this observed representation on
// declared Geometry fields. Original receipts and row fingerprints retain it.
func geometryObservationInput(value any) (string, error) {
	text, ok := value.(string)
	if !ok {
		return "", ErrProtocol
	}
	if text == "POINT (NaN NaN)" {
		return "POINT EMPTY", nil
	}
	return text, nil
}

func geometryCell(value any) (contract.Cell, error) {
	text, err := geometryObservationInput(value)
	if err != nil {
		return contract.Cell{}, err
	}
	return contract.Cell{Kind: contract.Text, Text: text}, nil
}
