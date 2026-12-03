package dynamodb

import "github.com/nyakang/nyadb/internal/db/jsondocument"

// DynamoDB adds an attribute-type object around every nested map/list, plus
// request/response envelopes. Its 32 logical levels can exceed 64 JSON levels.
func decodeNativeJSON(raw []byte, target any, maxBytes int) error {
	return jsondocument.DecodeDepth(raw, target, maxBytes, 128)
}
