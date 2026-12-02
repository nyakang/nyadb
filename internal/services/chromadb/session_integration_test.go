package chromadb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func nativeSession(t *testing.T, cfg connections.ChromaConfig, secret string) *Session {
	t.Helper()
	s, e := OpenScopedSession(context.Background(), 124, cfg, secret)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func nativeQueryLease(t *testing.T, s *Session, id uint64) contract.QueryLease {
	t.Helper()
	l, e := s.ReserveQuery(id)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(l.Release)
	return l
}
func nativeQuery(t *testing.T, l contract.QueryLease, source string) contract.SQLResult {
	t.Helper()
	r, e := l.Execute(context.Background(), "default_database", source)
	if e != nil || r.NativeJSON == "" || len(r.Steps) != 1 || r.Steps[0].State != "completed" {
		t.Fatal("native query failed", e, r.Steps)
	}
	return r
}
func TestChromaNativeSessionMetadataExactBatchesAndProjectionBounds(t *testing.T) {
	cfg, secret, dir := nativeConfig(t, false)
	c := nativeOpen(t, cfg, secret)
	original := nativeCollection(t, c, "native124-session")
	nativeDo(t, c, "POST", c.collectionsPath()+"/"+original.ID+"/add", `{"ids":["one","two"],"embeddings":[[1,0],[0,1]],"documents":["document 中文",null],"metadatas":[{"big":9007199254740993,"id":"metadata-id","document":"metadata-document"},null]}`)
	s := nativeSession(t, cfg, secret)
	namespaces, e := s.Namespaces(context.Background())
	if e != nil || len(namespaces) != 1 || namespaces[0].Ref.Catalog != "default_tenant" || namespaces[0].Ref.Schema != "default_database" {
		t.Fatal("scope lost", e)
	}
	objects, e := s.Browse(context.Background(), s.Namespace("default_database"))
	if e != nil {
		t.Fatal(e)
	}
	var object contract.ObjectRef
	for _, v := range objects {
		if v.Name == original.Name {
			object = v.Ref
		}
	}
	if object.Name != original.ID || object.Namespace() != s.Namespace("default_database") {
		t.Fatal("display name replaced UUID")
	}
	metadata, e := s.TableMetadata(context.Background(), object)
	if e != nil || metadata.Incarnation != original.ID || !strings.Contains(metadata.Definition, original.Name) {
		t.Fatal("original metadata lost", e)
	}
	foreign := s.Namespace("default_database")
	foreign.ProfileID++
	if _, e = s.Browse(context.Background(), foreign); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign scope accepted", e)
	}
	l := nativeQueryLease(t, s, 124)
	if _, e = s.ReserveQuery(124); !errors.Is(e, ErrInvalid) {
		t.Fatal("duplicate document accepted", e)
	}
	if e = l.Preconnect(context.Background()); e != nil {
		t.Fatal(e)
	}
	path := c.collectionsPath() + "/" + original.ID
	read := nativeQuery(t, l, "POST "+path+"/get\n"+`{"include":["documents","metadatas","embeddings"]}`)
	if len(read.Sets) != 2 || len(read.Sets[0].Rows) != 2 || len(read.Sets[0].Columns) != 4 {
		t.Fatal("native read projection missing")
	}
	var exact, null bool
	for _, row := range read.Sets[0].Rows {
		if row[0].Text == "one" {
			exact = row[1].Text == "document 中文" && strings.Contains(row[2].Text, "9007199254740993") && strings.Contains(row[2].Text, "metadata-id") && row[3].Kind == contract.JSON
		}
		if row[0].Text == "two" {
			null = row[1].Kind == contract.Null && row[2].Kind == contract.Null
		}
	}
	if !exact || !null {
		t.Fatal("native exact metadata/null/document collision lost")
	}
	query := nativeQuery(t, l, "POST "+path+"/query\n"+`{"query_embeddings":[[1,0],[0,1]],"n_results":2,"include":["documents","metadatas","embeddings","distances"]}`)
	if len(query.Sets) != 3 || query.Sets[0].Rows[0][0].Text != "one" || query.Sets[1].Rows[0][0].Text != "two" {
		t.Fatal("query batches flattened")
	}
	sinkError := errors.New("native124 sink stopped")
	sinkResult, e := l.ExecuteStream(context.Background(), "default_database", "POST "+path+"/get\n"+`{"include":["documents"]}`, func(_ int, columns []contract.Column, cells []contract.Cell) error {
		columns[0].Name = "changed"
		cells[0].Text = "changed"
		return sinkError
	})
	if !errors.Is(e, sinkError) || sinkResult.Sets[0].Columns[0].Name != "id" || sinkResult.Sets[0].Rows[0][0].Text == "changed" || sinkResult.Steps[0].State != "completed" || sinkResult.NativeJSON == "" {
		t.Fatal("sink mutated or discarded receipt", e)
	}
	vectors := make([][]int, 257)
	for i := range vectors {
		vectors[i] = []int{1, 0}
	}
	body, _ := json.Marshal(map[string]any{"query_embeddings": vectors, "n_results": 1, "include": []string{"documents"}})
	bounded, e := l.Execute(context.Background(), "default_database", "POST "+path+"/query\n"+string(body))
	if !errors.Is(e, ErrBounds) || len(bounded.Sets) != 1 || bounded.NativeJSON == "" || l.(contract.QueryLeaseStatus).CheckQueryLease() != nil {
		t.Fatal("projection bounds lost original response or connection", e)
	}
	var envelope queryReceipt
	if json.Unmarshal([]byte(bounded.NativeJSON), &envelope) != nil || !envelope.Current.ResponseComplete || envelope.Current.WriteOutcomeUnknown {
		t.Fatal("projection failure rewrote native outcome")
	}
	nativeQuery(t, l, "GET /api/v2/version")
	nativeDo(t, c, "PUT", path, `{"new_name":"native124-renamed"}`)
	renamed, e := s.TableMetadata(context.Background(), object)
	if e != nil || renamed.Name != "native124-renamed" || renamed.Object != object {
		t.Fatal("rename changed captured UUID", e)
	}
	nativeDo(t, c, "DELETE", c.collectionsPath()+"/native124-renamed", "")
	replacement := nativeCollection(t, c, "native124-renamed")
	if replacement.ID == original.ID {
		t.Fatal("fixture reused UUID")
	}
	if _, e = s.TableMetadata(context.Background(), object); !errors.Is(e, ErrIdentity) {
		t.Fatal("metadata substituted same-name replacement", e)
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if r, e := l.Execute(stopped, "default_database", "POST "+c.collectionsPath()+"\n"+`{"name":"must-not-execute124"}`); !errors.Is(e, context.Canceled) || r.NativeJSON != "" {
		t.Fatal("precancelled request dispatched", e)
	}
	nativeEvidence(t, dir, "native124-session.json", map[string]any{"namespace": s.Namespace("default_database"), "original_object": object, "metadata": metadata, "read": read, "query": query, "bounded": bounded, "replacement": replacement, "original_UUID_preserved": true, "sink_preserves_receipt": true, "projection_failure_retains_native": true})
	l.Release()
	if _, e = l.Replace(); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("released lease resurrected", e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = s.ReserveQuery(125); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("closed session reserved", e)
	}
}
func TestChromaNativeQueryOriginalLossCancellationCloseAndRecovery(t *testing.T) {
	direct, secret, dir := nativeConfig(t, false)
	proxy, _, _ := nativeConfig(t, true)
	observer := nativeOpen(t, direct, secret)
	for _, mode := range []string{"loss", "cancel", "close"} {
		t.Run(mode, func(t *testing.T) {
			original := nativeCollection(t, observer, "native124-fault-"+mode)
			s := nativeSession(t, proxy, secret)
			l := nativeQueryLease(t, s, 124)
			if e := l.Preconnect(context.Background()); e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			path := observer.collectionsPath() + "/" + original.ID
			source := "POST " + path + "/add\n" + `{"ids":["fault124-` + mode + `"],"embeddings":[[1,0]],"documents":["native124 acknowledged"]}`
			type result struct {
				r contract.SQLResult
				e error
			}
			done := make(chan result, 1)
			go func() { r, e := l.Execute(ctx, "default_database", source); done <- result{r, e} }()
			until := time.Now().Add(30 * time.Second)
			for {
				if _, e := os.Stat(filepath.Join(dir, "fault124-"+mode+".json")); e == nil {
					break
				}
				if time.Now().After(until) {
					t.Fatal("original server did not acknowledge")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if mode != "loss" {
				if _, e := l.Execute(context.Background(), "default_database", "GET /api/v2/version"); !errors.Is(e, ErrBusy) {
					t.Fatal("active executor accepted queued work", e)
				}
			}
			var closed chan error
			if mode == "cancel" {
				cancel()
			}
			if mode == "close" {
				closed = make(chan error, 1)
				go func() { closed <- s.Close() }()
			}
			var out result
			select {
			case out = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("executor did not return")
			}
			if !errors.Is(out.e, contract.ErrSQLSessionLost) || len(out.r.Steps) != 1 || out.r.Steps[0].State != "uncertain" {
				t.Fatal("original uncertain outcome lost", out.e, out.r.Steps)
			}
			var originalEnvelope queryReceipt
			if json.Unmarshal([]byte(out.r.NativeJSON), &originalEnvelope) != nil || originalEnvelope.Unknown == nil || !originalEnvelope.Unknown.WriteOutcomeUnknown {
				t.Fatal("original unknown receipt missing")
			}
			if mode == "close" {
				select {
				case e := <-closed:
					if e != nil {
						t.Fatal(e)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("close did not wait/return")
				}
				if _, e := l.Replace(); !errors.Is(e, contract.ErrRevoked) {
					t.Fatal("closed session recovered implicitly", e)
				}
			} else {
				if _, e := l.Execute(context.Background(), "default_database", source); !errors.Is(e, contract.ErrSQLSessionLost) {
					t.Fatal("lost lease accepted replay", e)
				}
				recovered, e := l.Replace()
				if e != nil {
					t.Fatal(e)
				}
				defer recovered.Release()
				if e = recovered.Preconnect(context.Background()); e != nil {
					t.Fatal(e)
				}
				read := nativeQuery(t, recovered, "POST "+path+"/get\n"+`{"include":["documents"]}`)
				var recoveredEnvelope queryReceipt
				if json.Unmarshal([]byte(read.NativeJSON), &recoveredEnvelope) != nil || recoveredEnvelope.Unknown == nil {
					t.Fatal("recovery discarded original uncertain write")
				}
				a, _ := json.Marshal(originalEnvelope.Unknown)
				b, _ := json.Marshal(recoveredEnvelope.Unknown)
				if !bytes.Equal(a, b) || len(read.Sets[0].Rows) != 1 || read.Sets[0].Rows[0][0].Text != "fault124-"+mode {
					t.Fatal("recovery replaced evidence or replayed")
				}
				if _, e = recovered.Execute(context.Background(), "default_database", source); !errors.Is(e, ErrWriteUnknown) {
					t.Fatal("uncertain document allowed another write", e)
				}
				originalEnvelope.Current = recoveredEnvelope.Current
				type replacementResult struct {
					lease contract.QueryLease
					err   error
				}
				start := make(chan struct{})
				replacements := make(chan replacementResult, 2)
				go func() { <-start; lease, err := recovered.Replace(); replacements <- replacementResult{lease, err} }()
				if mode == "loss" {
					go func() { <-start; lease, err := recovered.Replace(); replacements <- replacementResult{lease, err} }()
					close(start)
					var next contract.QueryLease
					for range 2 {
						r := <-replacements
						if r.err == nil {
							if next != nil {
								t.Fatal("one original lease produced two replacements")
							}
							next = r.lease
						} else if !errors.Is(r.err, contract.ErrRevoked) {
							t.Fatal(r.err)
						}
					}
					if next == nil {
						t.Fatal("explicit replacement missing")
					}
					defer next.Release()
					retained := nativeQuery(t, next, "GET /api/v2/version")
					var retainedEnvelope queryReceipt
					if json.Unmarshal([]byte(retained.NativeJSON), &retainedEnvelope) != nil || retainedEnvelope.Unknown == nil {
						t.Fatal("second replacement lost original unknown")
					}
					retainedRaw, _ := json.Marshal(retainedEnvelope.Unknown)
					if !bytes.Equal(a, retainedRaw) {
						t.Fatal("second replacement changed original unknown")
					}
				} else {
					finished := make(chan error, 1)
					go func() { <-start; finished <- s.Close() }()
					close(start)
					r := <-replacements
					if e := <-finished; e != nil {
						t.Fatal(e)
					}
					if r.err != nil && !errors.Is(r.err, contract.ErrRevoked) {
						t.Fatal(r.err)
					}
					if r.lease != nil {
						defer r.lease.Release()
						if !errors.Is(r.lease.(contract.QueryLeaseStatus).CheckQueryLease(), contract.ErrRevoked) {
							t.Fatal("close left a replacement published")
						}
					}
				}
			}
			rows, e := observer.Records(context.Background(), original, "get", json.RawMessage(`{"include":["documents"]}`))
			if e != nil {
				t.Fatal(e)
			}
			var records struct {
				IDs []string `json:"ids"`
			}
			if decode(rows.Body, &records) != nil || len(records.IDs) != 1 || records.IDs[0] != "fault124-"+mode {
				t.Fatal("close/recovery replayed original write")
			}
			nativeEvidence(t, dir, "native124-"+mode+".json", map[string]any{"uncertain_result": out.r, "after": originalEnvelope, "original_executor_returned": true, "explicit_recovery_no_replay": true, "unknown_write_blocks_further_writes": mode != "close", "close_disposes_original": mode == "close"})
		})
	}
}
