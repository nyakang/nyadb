package contract

// DataReadError retains the original qualified read's bounded native receipts.
// It is evidence of that attempt, not a replacement for a cached successful
// page or permission to retry. Err preserves cancellation/protocol semantics.
type DataReadError struct {
	Object     ObjectRef
	NativeJSON string
	Err        error
}

func (e *DataReadError) Error() string { return e.Err.Error() }
func (e *DataReadError) Unwrap() error { return e.Err }
