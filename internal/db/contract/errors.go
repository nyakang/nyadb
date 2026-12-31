package contract

import (
	"errors"
	"strings"
)

var (
	ErrTransactionRetry     = errors.New("serialization failure; retry the complete transaction")
	ErrDataConflict         = errors.New("record changed or disappeared; reload before saving")
	ErrDataExportChanged    = errors.New("export source or fields changed; refresh before exporting again")
	ErrDataExportIncomplete = errors.New("export did not read complete data")
	ErrDataReadOnly         = errors.New("table has no complete non-null unique key or is not transactional")
	ErrDataEditLimit        = errors.New("complete record exceeds the 1 MiB editor limit")
	ErrDataCommitUncertain  = errors.New("commit acknowledgement failed; verify before retrying")
	ErrDataPage             = errors.New("invalid MySQL data page")
	ErrDataTransactionLost  = errors.New("MySQL data transaction lost; refresh the table before starting another transaction")
	ErrSQLSessionLost       = errors.New("SQL session lost. Reconnect before executing another statement")
	ErrSQLSessionLimit      = errors.New("MySQL SQL tab session limit reached")
)

// DataExportError retains the original failed export observation. NativeJSON
// is an immutable provider receipt, not a later retry or a published file.
// Reason is one of source_changed, schema_changed, incomplete, read_failed,
// cancelled or sink_failed. Err remains available for cancellation/error checks.
type DataExportError struct {
	Object             ObjectRef
	Reason, NativeJSON string
	Err                error
}

func (e *DataExportError) Error() string { return e.Err.Error() }
func (e *DataExportError) Unwrap() error { return e.Err }

const (
	DataDefaultPageSize     = 100
	DataMaxPageSize         = 200
	DataEditMaxBytes        = 1 << 20
	DataExportFieldMaxBytes = 1 << 20
	DataExportRowMaxBytes   = 16 << 20
	DataMaxFilterRules      = 6
	DataMaxSortRules        = 4
	MaxDataImportRows       = 10000
	MaxDataImportBytes      = 16 << 20
)

func DataColumnGenerated(col StructureColumn) bool {
	extra := strings.ToUpper(col.Extra)
	return col.Generated || strings.Contains(extra, "VIRTUAL GENERATED") || strings.Contains(extra, "STORED GENERATED")
}
