package objectworkspace

import (
	"context"
	"encoding/json"
	"io"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
)

type nativeObjectExport struct {
	cancel  context.CancelFunc
	done    <-chan struct{}
	results <-chan nativeObjectExportResult
}
type nativeObjectExportResult struct {
	path string
	err  error
}

func (s *State) CanExportNativeObjectManagement(d *Document) bool {
	return d.NativeObjectManagementMode() && !d.loading && d.nativeObjects.export == nil && d.nativeObjects.last.Preview.Request.Path != "" && (s.deps.DocumentActive == nil || s.deps.DocumentActive(d.id)) && s.schemaReceiptPick != nil && s.schemaReceiptWrite != nil
}
func (s *State) ExportNativeObjectManagement(d *Document, services ui.Services) {
	if !s.CanExportNativeObjectManagement(d) {
		return
	}
	x := d.nativeObjects
	// A file is durable evidence only. Opaque recovery authority is excluded
	// by contract; no imported file can authorize verification or a mutation.
	raw, e := json.MarshalIndent(struct {
		Version                int
		Kind                   string
		Result                 contract.ObjectManagementResult
		VerificationGeneration uint64
		VerificationCurrent    bool
	}{1, "native-object-management-receipt", x.last.Clone(), x.lastVerificationGeneration, x.verificationFresh}, "", "  ")
	if e != nil {
		x.exportError = e.Error()
		return
	}
	raw = append(raw, '\n')
	pick, write := s.schemaReceiptPick, s.schemaReceiptWrite
	ctx, cancel := context.WithCancel(context.Background())
	out := make(chan nativeObjectExportResult, 1)
	done := make(chan struct{})
	x.export = &nativeObjectExport{cancel: cancel, done: done, results: out}
	x.exportError = ""
	go func() {
		defer close(done)
		defer cancel()
		var result nativeObjectExportResult
		if result.err = ctx.Err(); result.err == nil {
			path, err := pick("original-object-management-receipt.json")
			result.err = err
			if err == nil && path != "" {
				if result.err = ctx.Err(); result.err == nil {
					result.err = write(path, func(w io.Writer) error {
						if e := ctx.Err(); e != nil {
							return e
						}
						if n, e := w.Write(raw); e != nil {
							return e
						} else if n != len(raw) {
							return io.ErrShortWrite
						}
						return ctx.Err()
					})
					if result.err == nil {
						result.path = path
					}
				}
			}
		}
		out <- result
		services.Invalidate()
	}()
}
func (s *State) CancelNativeObjectExport(d *Document) {
	if d.NativeObjectManagementMode() && d.nativeObjects.export != nil {
		d.nativeObjects.export.cancel()
	}
}
func (s *State) consumeNativeObjectExport(d *Document) {
	x := d.nativeObjects
	if x.export == nil {
		return
	}
	select {
	case r := <-x.export.results:
		x.export.cancel()
		x.export = nil
		if r.err != nil {
			x.exportError = r.err.Error()
		} else if r.path != "" {
			x.exportPath = r.path
		}
	default:
	}
}
