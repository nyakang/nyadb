package victoriametrics

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func TestVictoriaMetricsNativeQueryFileBoundsAndOriginalExpression(t *testing.T) {
	cfg, _ := nativeConfig(t)
	session := nativeSession(t, 1413, cfg)
	lease := nativeLease(t, session, 14103)
	file := lease.(contract.QueryFileLease)
	ctx := context.Background()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	for _, test := range []struct {
		name, source string
		ctx          context.Context
		want         error
	}{
		{"oversize", strings.Repeat("x", RequestLimit+1), ctx, ErrBounds},
		{"invalid UTF8", string([]byte{0xff}), ctx, ErrInvalid},
		{"canceled", "native138_metric", canceled, context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			r, e := file.ExecuteFile(test.ctx, "metrics", strings.NewReader(test.source))
			if !errors.Is(e, test.want) || r.NativeJSON != "" {
				t.Fatal("invalid file submitted", e)
			}
		})
	}
	marker := errors.New("original file read failed")
	reader, writer := io.Pipe()
	_ = writer.CloseWithError(marker)
	if r, e := file.ExecuteFile(ctx, "metrics", reader); !errors.Is(e, marker) || r.NativeJSON != "" {
		t.Fatal("file read error submitted", e)
	}
	_ = reader.Close()
	source := "# MetricsQL file; do not split\nWITH (x = native138_metric[1h])\nx\n"
	result, e := file.ExecuteFile(ctx, "metrics", strings.NewReader(source))
	if e != nil || len(result.Rows) != 3 || result.Steps[0].SQL != source || !resultReceipt(t, result).Current.ResponseComplete {
		t.Fatal("original file changed", e)
	}
	bad, e := file.ExecuteFile(ctx, "metrics", strings.NewReader("bad("))
	if e == nil || bad.Steps[0].State != "failed" || !resultReceipt(t, bad).Current.ResponseComplete {
		t.Fatal("native file error lost", e)
	}
	fresh, e := lease.Execute(ctx, "metrics", "native138_metric[1h]")
	if e != nil || len(fresh.Rows) != 3 {
		t.Fatal("preflight or syntax error poisoned lease", e)
	}
	evidence(t, "native141-files.json", map[string]any{"bounds_reject_before_submit": true, "original_expression": true, "native_error_receipt": true, "lease_remains_usable": true, "file": result, "error": bad, "fresh": fresh})
}
