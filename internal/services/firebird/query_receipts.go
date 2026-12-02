package firebird

import (
	"encoding/json"
	"errors"

	"github.com/nyakang/nyadb/internal/db/contract"
)

var ErrSQLTextEncoding = errors.New("Firebird 连接字符集无法无损表示 SQL；请修改字符或使用匹配的连接字符集")

const sqlTextEncodingRejection = "SQL text cannot be represented losslessly by the original Firebird connection encoding"

type sqlTextEncodingError struct{ cause error }

func (e *sqlTextEncodingError) Error() string        { return ErrSQLTextEncoding.Error() }
func (e *sqlTextEncodingError) Unwrap() error        { return e.cause }
func (e *sqlTextEncodingError) Is(target error) bool { return target == ErrSQLTextEncoding }

// Keep complete original responses in the explicit receipt viewer. Ordinary
// errors expose only the fixed message for our pinned agent's encoding guard;
// all other native messages remain confined to their original receipt.
func translateQueryEncodingError(result contract.SQLResult, err error) (contract.SQLResult, error) {
	var receipts []writeReceipt
	if err == nil || json.Unmarshal([]byte(result.NativeJSON), &receipts) != nil {
		return result, err
	}
	for i, receipt := range receipts {
		remote := receipt.Receipt.RemoteError
		if !receipt.Receipt.ExecutorAcknowledged || remote == nil || remote.Code != -1 || remote.ContractVersion != 1 || remote.Category != "protocol" || remote.Stage != "request" || remote.OperationOutcome != "not_started" || remote.SessionDisposition != "keep" || remote.Retryable {
			continue
		}
		var response struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(receipt.Original, &response) == nil && response.Error.Message == sqlTextEncodingRejection {
			err = &sqlTextEncodingError{cause: err}
			if i < len(result.Steps) && result.Steps[i].State == "not_started" {
				result.Steps[i].Error = ErrSQLTextEncoding.Error()
			}
		}
	}
	return result, err
}
