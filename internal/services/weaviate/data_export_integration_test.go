package weaviate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type shortDataWriter struct{}

func (shortDataWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestWeaviateNativeDataCompleteExportsAndOriginalValues(t *testing.T) {
	cfg, _ := nativeConfig(t)
	c := nativeClient(t)
	createClass(t, c, "DataExportObjects", nil)
	objects := make([]any, 237)
	long := strings.Repeat("猫😀", 1200)
	for i := range objects {
		text := fmt.Sprintf("document 中文 %d", i)
		if i == 0 {
			text = long
		}
		objects[i] = map[string]any{"class": "DataExportObjects", "id": fmt.Sprintf("00000000-0000-4000-8000-%012d", 1000+i), "properties": map[string]any{"text": text, "exact": int64(9007199254740993)}, "vector": []int{1, i % 2, 3}}
	}
	nativeDo(t, c, "POST", "/v1/batch/objects", map[string]any{"objects": objects})
	s := nativeSession(t, 135, cfg)
	l := nativeDataLease(t, s, "DataExportObjects")
	var full bytes.Buffer
	if e := l.jsonl(context.Background(), l.object, &full); e != nil {
		t.Fatal(e)
	}
	lines := bytes.Split(bytes.TrimSuffix(full.Bytes(), []byte{'\n'}), []byte{'\n'})
	if len(lines) != 237 {
		t.Fatal("export stopped at page boundary", len(lines))
	}
	seen := map[string]bool{}
	for _, line := range lines {
		var row map[string]any
		if decode(line, &row) != nil || len(row) != 8 {
			t.Fatal("native record shape")
		}
		id, ok := row["id"].(string)
		if !ok || seen[id] {
			t.Fatal("duplicate native id")
		}
		seen[id] = true
		if row["creationTimeUnix"].(json.Number) == "0" || row["lastUpdateTimeUnix"].(json.Number) == "0" {
			t.Fatal("timestamp lost")
		}
		props := row["properties"].(map[string]any)
		if props["exact"] != json.Number("9007199254740992") {
			t.Fatal("native numeric changed", props)
		}
		if id == "00000000-0000-4000-8000-000000001000" && props["text"] != long {
			t.Fatal("long export truncated")
		}
	}
	var rows [][]contract.DataValue
	opts := contract.DataOptions{Object: l.object}
	if e := l.exportRows(context.Background(), 135, "Weaviate", l.object.Name, opts, []string{"id", "properties", "creationTimeUnix"}, func(v []contract.DataValue) error { rows = append(rows, v); return nil }); e != nil {
		t.Fatal(e)
	}
	if len(rows) != 237 || rows[0][1].Kind != contract.JSON || rows[0][2].Kind != contract.Integer {
		t.Fatal("typed export")
	}
	sinkErr := errors.New("original export destination failed")
	calls := 0
	e := l.exportRows(context.Background(), 135, "Weaviate", l.object.Name, opts, nil, func([]contract.DataValue) error { calls++; return sinkErr })
	if !errors.Is(e, sinkErr) || calls != 1 {
		t.Fatal("sink retry", e, calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	calls = 0
	e = l.exportRows(ctx, 135, "Weaviate", l.object.Name, opts, nil, func([]contract.DataValue) error { calls++; cancel(); return nil })
	if !errors.Is(e, context.Canceled) || calls != 1 {
		t.Fatal("canceled export continued", e, calls)
	}
	if e = l.jsonl(context.Background(), l.object, shortDataWriter{}); !errors.Is(e, io.ErrShortWrite) {
		t.Fatal("short file write", e)
	}
	for _, fields := range [][]string{{"id", "id"}, {"unknown"}} {
		if e = l.exportRows(context.Background(), 135, "Weaviate", l.object.Name, opts, fields, func([]contract.DataValue) error { return nil }); !errors.Is(e, contract.ErrUnsupported) {
			t.Fatal("invalid field", e)
		}
	}
	page := nativeDataPage(t, l, 0, 1)
	row, e := l.row(context.Background(), 135, "Weaviate", l.object.Name, *page.RowRefs[0])
	if e != nil || row.PreviewSnapshot == nil || row.Snapshot.Metadata == "" {
		t.Fatal("complete original preview", e)
	}
	if e = os.WriteFile(filepath.Join(os.Getenv("NYADB_WEAVIATE_EVIDENCE"), "native135-full.jsonl"), full.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	evidence(t, "native135-export.json", map[string]any{"object": l.object, "rows": len(lines), "typed_export_rows": len(rows), "full_properties_preserved": true, "native_numeric_preserved": true, "sink_error_not_replayed": true, "original_cancel_stopped": true, "short_write_rejected": true, "complete_preview": row.PreviewSnapshot})
	// A schema change between native batches cannot produce a successful file.
	calls = 0
	e = l.exportRows(context.Background(), 135, "Weaviate", l.object.Name, opts, nil, func([]contract.DataValue) error {
		calls++
		if calls == 200 {
			nativeDo(t, c, "POST", "/v1/schema/DataExportObjects/properties", map[string]any{"name": "changed", "dataType": []string{"text"}})
		}
		return nil
	})
	if !errors.Is(e, contract.ErrDataConflict) || calls != 200 {
		t.Fatal("schema change during export", e, calls)
	}
}
