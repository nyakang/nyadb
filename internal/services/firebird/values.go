// Package firebird adapts managed Firebird sessions to neutral workbench models.
package firebird

import (
	"encoding/json"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/agentbridge"
)

// DecodeValue accepts the lossless managed Firebird wire representation.
// Binary display strings from an unmodified upstream agent are never guessed.
func DecodeValue(typ string, raw json.RawMessage) (contract.Cell, error) {
	switch strings.ToUpper(typ) {
	case "BLOB SUB_TYPE BINARY":
		typ = "BLOB"
	case "BLOB SUB_TYPE TEXT":
		typ = "TEXT"
	case "INT128":
		typ = "HUGEINT"
	}
	return agentbridge.DecodeStandardValue(typ, raw)
}
