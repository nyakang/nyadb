package contract

// QueryLanguageLease exposes an immutable native parser choice captured by the
// original physical lease. Empty means no explicit native language contract.
// A workbench can reject a replacement with a different language before it
// opens a connection or sends a document's text.
type QueryLanguageLease interface {
	QueryLanguage() string
}
