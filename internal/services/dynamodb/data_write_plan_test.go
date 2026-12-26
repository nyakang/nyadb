package dynamodb

import (
	"bytes"
	"errors"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestDynamoDBItemFromEditKeepsPlainDocumentAndCanonicalKey(t *testing.T) {
	table := Table{Name: "writes", PartitionKey: Key{Name: "pk", Type: "S"}, SortKey: &Key{Name: "sk", Type: "N"}}
	current := []byte(`{"pk":"old","sk":1,"_id":"user","amount":{"$dbxDynamoDb":{"version":1,"type":"number","value":"12345678901234567890.123456789012345678"}}}`)
	nativeKey, err := DocumentItem([]byte(`{"pk":"old","sk":1}`))
	if err != nil {
		t.Fatal(err)
	}
	oldKey, item, err := itemFromEdit(table, contract.DataEdit{Kind: "update", Values: map[string]contract.DataValue{
		"key":      {Kind: contract.JSON, Text: `{"pk":"new","sk":2}`},
		"document": {Kind: contract.JSON, Text: `{"pk":"ignored","sk":9,"_id":"user","payload":"changed"}`},
	}}, current, nativeKey)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(item, []byte(`"payload":"changed"`)) || bytes.Contains(item, []byte(`"$dbxDynamoDb"`)) {
		t.Fatalf("unexpected plain item %s", item)
	}
	if !bytes.Contains(item, []byte(`"pk":"new"`)) || !bytes.Contains(item, []byte(`"sk":2`)) {
		t.Fatalf("key edit was not merged %s", item)
	}
	if !bytes.Contains(oldKey, []byte(`"pk":"old"`)) || !bytes.Contains(oldKey, []byte(`"sk":1`)) {
		t.Fatalf("old key was not converted to plain form %s", oldKey)
	}
}

func TestDynamoDBItemFromEditRejectsExtraKeyFields(t *testing.T) {
	table := Table{Name: "writes", PartitionKey: Key{Name: "pk", Type: "S"}, SortKey: &Key{Name: "sk", Type: "N"}}
	nativeKey, _ := DocumentItem([]byte(`{"pk":"old","sk":1}`))
	_, _, err := itemFromEdit(table, contract.DataEdit{Kind: "update", Values: map[string]contract.DataValue{
		"key":      {Kind: contract.JSON, Text: `{"pk":"new","sk":2,"payload":"forbidden"}`},
		"document": {Kind: contract.JSON, Text: `{"pk":"old","sk":1}`},
	}}, []byte(`{"pk":"old","sk":1}`), nativeKey)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("extra key field accepted: %v", err)
	}
}

func TestDynamoDBWriteAdmissionBlocksAfterUnknownReceipt(t *testing.T) {
	l := &dataLease{writeBlocked: true}
	if !errors.Is(l.writeAdmission(), contract.ErrDataCommitUncertain) {
		t.Fatal("unknown native result did not block subsequent writes")
	}
	if dynamodbWritePresentation().ReplaceLabel == "" || dynamodbReceiptPresentation().ExportFilename == "" {
		t.Fatal("missing immutable write presentation")
	}
}
