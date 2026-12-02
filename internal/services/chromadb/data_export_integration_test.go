package chromadb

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

type chromaShortWriter struct{}

func (chromaShortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestChromaNativeDataCompleteExportsFiltersAndOriginalIdentity(t *testing.T) {
	cfg, secret, dir := nativeConfig(t, false)
	c := nativeOpen(t, cfg, secret)
	collection := nativeCollection(t, c, "native127-export")
	path := c.collectionsPath() + "/" + collection.ID
	ids := make([]string, 237)
	vectors := make([][]int, 237)
	docs := make([]any, 237)
	metadata := make([]any, 237)
	uris := make([]any, 237)
	for i := range ids {
		ids[i] = fmt.Sprintf("id-%03d", i)
		vectors[i] = []int{1, i % 2}
		docs[i] = fmt.Sprintf("document 中文 %d", i)
		metadata[i] = map[string]any{"big": json.Number("9007199254740993"), "selected": i%3 == 0}
		if i == 0 {
			docs[i] = strings.Repeat("猫😀", 1200)
			uris[i] = "file:///native127/source.png"
		}
	}
	docs[236], metadata[236] = nil, nil
	raw, _ := json.Marshal(map[string]any{"ids": ids, "embeddings": vectors, "documents": docs, "metadatas": metadata, "uris": uris})
	nativeDo(t, c, "POST", path+"/add", string(raw))
	s := nativeSession(t, cfg, secret)
	object := s.namespace().Object("collection", collection.ID)
	l := nativeDataLease(t, s, object)
	var full bytes.Buffer
	if e := l.jsonl(context.Background(), object, &full); e != nil {
		t.Fatal(e)
	}
	lines := bytes.Split(bytes.TrimSuffix(full.Bytes(), []byte{'\n'}), []byte{'\n'})
	if len(lines) != len(ids) {
		t.Fatal("full export stopped at page bound", len(lines))
	}
	seen := map[string]bool{}
	for _, line := range lines {
		var row map[string]json.RawMessage
		if decode(line, &row) != nil || len(row) != 5 {
			t.Fatal("native JSONL shape lost")
		}
		var id string
		if decode(row["id"], &id) != nil || seen[id] {
			t.Fatal("native export duplicate or invalid ID")
		}
		seen[id] = true
		if id == "id-000" {
			var doc string
			_ = decode(row["document"], &doc)
			if doc != docs[0] || !bytes.Contains(row["metadata"], []byte("9007199254740993")) {
				t.Fatal("export truncated/rounded original")
			}
		}
		if id == "id-236" && !bytes.Equal(row["document"], []byte("null")) {
			t.Fatal("export converted null")
		}
	}
	options := contract.DataOptions{Object: object, FilterColumn: "metadata", FilterMode: "chromadb_where", FilterValue: `{"where":{"selected":true}}`}
	var filtered [][]contract.DataValue
	if e := l.exportRows(context.Background(), object.ProfileID, object.Schema, object.Name, options, []string{"id", "metadata", "document"}, func(row []contract.DataValue) error { filtered = append(filtered, row); return nil }); e != nil {
		t.Fatal(e)
	}
	if len(filtered) != 79 {
		t.Fatal("filtered export changed native scope", len(filtered))
	}
	if filtered[0][1].Kind != contract.JSON || filtered[0][2].Kind != contract.Text {
		t.Fatal("export lost typed fields")
	}
	sinkError := errors.New("native127 sink stopped")
	calls := 0
	e := l.exportRows(context.Background(), object.ProfileID, object.Schema, object.Name, contract.DataOptions{Object: object}, nil, func([]contract.DataValue) error { calls++; return sinkError })
	if !errors.Is(e, sinkError) || calls != 1 {
		t.Fatal("sink failure replayed or discarded", e, calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	calls = 0
	e = l.exportRows(ctx, object.ProfileID, object.Schema, object.Name, contract.DataOptions{Object: object}, nil, func([]contract.DataValue) error { calls++; cancel(); return nil })
	if !errors.Is(e, context.Canceled) || calls != 1 {
		t.Fatal("cancelled export continued", e, calls)
	}
	if e = l.jsonl(context.Background(), object, chromaShortWriter{}); !errors.Is(e, io.ErrShortWrite) {
		t.Fatal("short file write hidden", e)
	}
	for _, fields := range [][]string{{"id", "id"}, {"unknown"}} {
		if e = l.exportRows(context.Background(), object.ProfileID, object.Schema, object.Name, options, fields, func([]contract.DataValue) error { return nil }); !errors.Is(e, contract.ErrUnsupported) {
			t.Fatal("invalid export fields accepted", e)
		}
	}
	foreign := object
	foreign.ProfileID++
	if e = l.jsonl(context.Background(), foreign, &bytes.Buffer{}); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign export target accepted", e)
	}
	if e = os.WriteFile(filepath.Join(dir, "native127-full.jsonl"), full.Bytes(), 0600); e != nil {
		t.Fatal(e)
	}
	nativeEvidence(t, dir, "native127-export.json", map[string]any{"object": object, "records": len(lines), "filtered": filtered, "short_write_rejected": true, "cancelled_original_stopped": true, "sink_error_not_replayed": true, "nulls_and_exact_int64_preserved": true})
	renamed := nativeCollection(t, c, "native127-replacement")
	old := nativeDataLease(t, s, s.namespace().Object("collection", renamed.ID))
	nativeDo(t, c, "DELETE", c.collectionsPath()+"/"+renamed.Name, "")
	replacement := nativeCollection(t, c, renamed.Name)
	var output bytes.Buffer
	if e = old.jsonl(context.Background(), old.object, &output); !errors.Is(e, ErrIdentity) || output.Len() != 0 {
		t.Fatal("export substituted same-name replacement", e)
	}
	nativeEvidence(t, dir, "native127-replacement.json", map[string]any{"original": renamed, "replacement": replacement, "replacement_untouched": true})
	l.Close()
	if e = l.jsonl(context.Background(), object, &bytes.Buffer{}); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("closed export lease reused", e)
	}
}
