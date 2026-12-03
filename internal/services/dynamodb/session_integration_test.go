package dynamodb

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func sessionFixture(t *testing.T) nativeFixture {
	t.Helper()
	if os.Getenv("NYADB_DYNAMODB_SESSION_IT") != "1" {
		t.Skip("owned session fixture required")
	}
	return executionFixture(t)
}
func session179(t *testing.T, profile int64, cfg connections.DynamoDBConfig, secret, token string) *Session {
	t.Helper()
	s, e := OpenScopedSession(t.Context(), profile, cfg, secret, token)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func lease179(t *testing.T, s *Session, id uint64) contract.QueryLease {
	t.Helper()
	l, e := s.ReserveQuery(id)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(l.Release)
	return l
}
func receipt179(t *testing.T, out contract.SQLResult) queryReceipt {
	t.Helper()
	var r queryReceipt
	if json.Unmarshal([]byte(out.NativeJSON), &r) != nil {
		t.Fatal("missing full native receipts")
	}
	return r
}
func await179[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(15 * time.Second):
		t.Fatal("original executor did not acknowledge")
		var v T
		return v
	}
}

// Every response comes from the real owned native server before fault injection.
func forward179(t *testing.T, f nativeFixture, hook func(http.ResponseWriter, *http.Request, []byte, int, []byte) bool) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			return
		}
		req, e := http.NewRequestWithContext(context.Background(), "POST", f.Endpoint+"/", bytes.NewReader(raw))
		if e != nil {
			t.Error(e)
			return
		}
		req.Header = r.Header.Clone()
		res, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Error(e)
			return
		}
		defer res.Body.Close()
		body, e := io.ReadAll(res.Body)
		if e != nil {
			t.Error(e)
			return
		}
		if hook != nil && hook(w, r, raw, res.StatusCode, body) {
			return
		}
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.WriteHeader(res.StatusCode)
		_, _ = w.Write(body)
	})
}
func drop179(w http.ResponseWriter) {
	conn, _, e := w.(http.Hijacker).Hijack()
	if e == nil {
		conn.Close()
	}
}
func select179(f nativeFixture, id string) string {
	return fmt.Sprintf(`SELECT * FROM "%s" WHERE "pk"='%s' AND "sk"=1`, f.Table, id)
}
func insert179(f nativeFixture, id string) string {
	return fmt.Sprintf(`INSERT INTO "%s" VALUE {'pk':'%s','sk':1,'value':'applied'}`, f.Table, id)
}

func TestDynamoDBNativeSessionMetadataAndProjection(t *testing.T) {
	f := sessionFixture(t)
	ctx := t.Context()
	var calls atomic.Int32
	proxy := httptest.NewServer(forward179(t, f, func(_ http.ResponseWriter, r *http.Request, _ []byte, _ int, _ []byte) bool {
		calls.Add(1)
		return false
	}))
	defer proxy.Close()
	cfg := config(f)
	cfg.Endpoint = proxy.URL
	s := session179(t, 179, cfg, f.Secret, f.Token)
	ns, e := s.Namespaces(ctx)
	if e != nil || len(ns) != 1 || ns[0].Ref != s.Namespace("us-east-1") {
		t.Fatal("region identity", e)
	}
	objects, e := s.Browse(ctx, s.Namespace(""))
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, o := range objects {
		if o.Ref == s.Namespace("").Object("table", f.Table) {
			found = true
		}
	}
	if !found {
		t.Fatal("native table list")
	}
	table, e := s.TableMetadata(ctx, s.Namespace("").Object("table", f.Table))
	if e != nil || table.Editable || table.Incarnation != "" || len(table.Indexes) != 2 || len(table.Columns) != 3 || !json.Valid([]byte(table.Definition)) {
		t.Fatal("metadata observation", e)
	}
	before := calls.Load()
	bad := s.Namespace("")
	bad.ProfileID++
	if _, e = s.Browse(ctx, bad); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign profile")
	}
	bad = s.Namespace("")
	bad.Catalog = "foreign"
	if _, e = s.TableMetadata(ctx, bad.Object("table", f.Table)); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign region")
	}
	if _, e = s.ReserveQuery(0); !errors.Is(e, ErrInvalid) {
		t.Fatal("zero document")
	}
	l := lease179(t, s, 17901)
	other := lease179(t, s, 17902)
	if _, e = s.ReserveQuery(17901); !errors.Is(e, ErrInvalid) {
		t.Fatal("duplicate document")
	}
	for n := uint64(3); n <= 32; n++ {
		lease179(t, s, 17900+n)
	}
	if _, e = s.ReserveQuery(18000); !errors.Is(e, contract.ErrSQLSessionLimit) {
		t.Fatal("lease bound")
	}
	if _, e = l.Execute(ctx, "other-region", select179(f, "session179")); !errors.Is(e, ErrInvalid) {
		t.Fatal("wrong region")
	}
	if _, e = l.Execute(ctx, "", "POST /foreign {} "); !errors.Is(e, ErrInvalid) {
		t.Fatal("foreign language")
	}
	if _, e = l.Execute(ctx, "", select179(f, "session179")+";DELETE FROM x"); !errors.Is(e, ErrInvalid) {
		t.Fatal("multi statement")
	}
	if calls.Load() != before {
		t.Fatal("reservation/invalid statement performed IO")
	}
	if l.(contract.QueryLanguageLease).QueryLanguage() != "dynamodb" {
		t.Fatal("native language")
	}
	if e = l.Preconnect(ctx); e != nil {
		t.Fatal(e)
	}
	if e = other.Preconnect(ctx); e != nil {
		t.Fatal(e)
	}
	if l.(*queryLease).client == other.(*queryLease).client {
		t.Fatal("shared physical executor")
	}
	item := map[string]any{"pk": "session179", "sk": 1, "_id": "user _id", "big": tagged("number", "9007199254740993"), "decimal": tagged("number", "12345678901234567890.123456789012345678"), "binary": tagged("binary", "AP+A"), "tags": tagged("stringSet", []any{"a", "中文"}), "nothing": nil}
	inserted, e := l.Execute(ctx, "", dbxText(t, "INSERT ITEM", f.Table, map[string]any{"pk": "session179", "sk": 1}, item, nil, nil))
	if e != nil || inserted.AffectedRows != 1 || len(receipt179(t, inserted).Current.Receipts) != 2 {
		t.Fatal("DBX receipt chain", e)
	}
	read, e := other.ExecuteStream(ctx, "us-east-1", select179(f, "session179"), func(_ int, columns []contract.Column, row []contract.Cell) error {
		if len(columns) > 0 {
			columns[0].Name = "corrupted"
		}
		if len(row) > 0 {
			row[0].Text = "corrupted"
			for i := range row[0].Bytes {
				row[0].Bytes[i] = 42
			}
		}
		return nil
	})
	if e != nil || len(read.Sets) != 2 || len(read.Sets[0].Rows) != 1 {
		t.Fatal("typed projection", e)
	}
	cells := map[string]contract.Cell{}
	for i, c := range read.Sets[0].Columns {
		cells[c.Name] = read.Sets[0].Rows[0][i]
	}
	if cells["big"].Kind != contract.Integer || cells["big"].Text != "9007199254740993" || cells["decimal"].Text != "12345678901234567890.123456789012345678" || !bytes.Equal(cells["binary"].Bytes, []byte{0, 255, 128}) || cells["nothing"].Kind != contract.Null || cells["_id"].Text != "user _id" {
		t.Fatal("typed cells changed", cells)
	}
	if !bytes.Contains([]byte(cells["tags"].Text), []byte("stringSet")) {
		t.Fatal("set type lost")
	}
	duplicate, e := l.Execute(ctx, "", dbxText(t, "INSERT ITEM", f.Table, map[string]any{"pk": "session179", "sk": 1}, item, nil, nil))
	var native *NativeError
	if !errors.As(e, &native) || errors.Is(e, contract.ErrSQLSessionLost) || duplicate.Recovery != nil || duplicate.Steps[0].State != "failed" {
		t.Fatal("native rejection retired lease", e)
	}
	if e = l.(contract.QueryLeaseStatus).CheckQueryLease(); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s.Close()
	if e = l.Preconnect(ctx); !errors.Is(e, contract.ErrRevoked) {
		t.Fatal("closed lease revived")
	}
	saveEvidence(t, f, "native-session179-metadata-query", map[string]any{"namespaces": ns, "objects": objects, "table": table, "inserted": inserted, "read": read, "duplicate": duplicate, "reservations_no_io": true, "isolated_executors": true, "closed_revoked": true})
}

type sessionResult179 struct {
	out contract.SQLResult
	err error
}

func TestDynamoDBNativeSessionRecovery(t *testing.T) {
	f := sessionFixture(t)
	for _, mode := range []string{"loss", "cancel", "release", "close", "readloss", "dbx_loss", "sink"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			id := "session179_" + mode
			source := insert179(f, id)
			if mode == "dbx_loss" {
				source = dbxText(t, "INSERT ITEM", f.Table, map[string]any{"pk": id, "sk": 1}, map[string]any{"pk": id, "sk": 1, "value": "applied"}, nil, nil)
			}
			direct, e := Open(ctx, config(f), f.Secret, f.Token)
			if e != nil {
				t.Fatal(e)
			}
			defer direct.Close()
			if mode == "readloss" {
				execute178(t, direct, source, 10)
				source = select179(f, id)
			}
			arrived, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var armed atomic.Bool
			armed.Store(true)
			var writes, reads atomic.Int32
			var mu sync.Mutex
			var original []byte
			proxy := httptest.NewServer(forward179(t, f, func(w http.ResponseWriter, r *http.Request, raw []byte, status int, body []byte) bool {
				op := strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "DynamoDB_20120810.")
				isRead := ReadOnly(Request{Operation: op, Body: raw})
				if op == "ExecuteStatement" || op == "PutItem" {
					if isRead {
						reads.Add(1)
					} else {
						writes.Add(1)
					}
					if mode != "sink" && armed.CompareAndSwap(true, false) {
						if status != 200 {
							t.Error("native request failed before fault", status)
						}
						mu.Lock()
						original = bytes.Clone(body)
						mu.Unlock()
						close(arrived)
						if mode == "cancel" || mode == "release" || mode == "close" {
							<-release
						}
						drop179(w)
						return true
					}
				}
				return false
			}))
			defer proxy.Close()
			defer unblock()
			cfg := config(f)
			cfg.Endpoint = proxy.URL
			s := session179(t, 179, cfg, f.Secret, f.Token)
			l := lease179(t, s, 17903)
			callctx, cancel := context.WithCancel(ctx)
			defer cancel()
			done := make(chan sessionResult179, 1)
			sinkError := errors.New("owned display sink stopped")
			go func() {
				var out contract.SQLResult
				var e error
				if mode == "sink" {
					out, e = l.ExecuteStream(callctx, "", source, func(int, []contract.Column, []contract.Cell) error { return sinkError })
				} else {
					out, e = l.Execute(callctx, "", source)
				}
				done <- sessionResult179{out, e}
			}()
			if mode != "sink" {
				await179(t, arrived)
			}
			if mode == "cancel" || mode == "release" || mode == "close" {
				if _, e = l.Execute(ctx, "", select179(f, id)); !errors.Is(e, ErrBusy) {
					t.Fatal("parallel executor admitted", e)
				}
				switch mode {
				case "cancel":
					cancel()
				case "release":
					l.Release()
				case "close":
					s.Close()
				}
			}
			first := await179(t, done)
			unblock()
			r := receipt179(t, first.out)
			if mode == "sink" {
				if !errors.Is(first.err, sinkError) || first.out.Recovery != nil || first.out.Steps[0].State != "completed" || r.Current.Receipts[0].WriteOutcomeUnknown {
					t.Fatal("display failure changed native outcome", first.err)
				}
			} else {
				if !errors.Is(first.err, contract.ErrSQLSessionLost) || (first.out.Recovery != nil) != (mode != "readloss") {
					t.Fatal("original uncertainty", first.err)
				}
				last := r.Current.Receipts[len(r.Current.Receipts)-1]
				if last.WriteOutcomeUnknown != (mode != "readloss") || !last.Submitted {
					t.Fatal("original classification")
				}
			}
			nextSession := session179(t, 179, cfg, f.Secret, f.Token)
			next := lease179(t, nextSession, 17903)
			if first.out.Recovery != nil {
				if first.out.Recovery.QueryRecoveryScope() != s.Namespace("") || first.out.Recovery.QueryRecoveryDocument() != 17903 {
					t.Fatal("wrong evidence scope")
				}
				for _, variant := range []string{"profile", "document", "endpoint", "region", "access", "secret", "token"} {
					changed, profile, doc, secret, token := cfg, int64(179), uint64(17903), f.Secret, f.Token
					switch variant {
					case "profile":
						profile++
					case "document":
						doc++
					case "endpoint":
						changed.Endpoint = f.Endpoint
					case "region":
						changed.Region = "us-west-2"
					case "access":
						changed.AccessKeyID += "A"
					case "secret":
						secret += "A"
					case "token":
						token += "A"
					}
					foreign := session179(t, profile, changed, secret, token)
					foreignLease := lease179(t, foreign, doc)
					before := writes.Load() + reads.Load()
					if e = foreignLease.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.out.Recovery); !errors.Is(e, ErrInvalid) {
						t.Fatal("foreign recovery", variant, e)
					}
					if writes.Load()+reads.Load() != before {
						t.Fatal("restore performed IO")
					}
					foreign.Close()
				}
				if e = next.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.out.Recovery); e != nil {
					t.Fatal(e)
				}
				if e = next.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.out.Recovery); e != nil {
					t.Fatal("idempotent restore", e)
				}
			}
			if e = next.Preconnect(ctx); e != nil {
				t.Fatal(e)
			}
			if first.out.Recovery != nil {
				if e = next.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.out.Recovery); !errors.Is(e, ErrInvalid) {
					t.Fatal("post-connect restore admitted")
				}
			}
			later, e := next.Execute(ctx, "", select179(f, id))
			if e != nil {
				t.Fatal("explicit read failed", e)
			}
			laterR := receipt179(t, later)
			if !reflect.DeepEqual(r.Unknown, laterR.Unknown) {
				t.Fatal("read overwrote unknown receipt")
			}
			if first.out.Recovery != nil {
				blocked, e := next.Execute(ctx, "", insert179(f, id+"_replay"))
				if !errors.Is(e, contract.ErrQueryWriteUnknown) || blocked.Steps[0].State != "not_started" || len(receipt179(t, blocked).Current.Receipts) != 0 {
					t.Fatal("write replayed", e)
				}
				replacement, e := next.Replace()
				if e != nil {
					t.Fatal(e)
				}
				defer replacement.Release()
				blocked, e = replacement.Execute(ctx, "", source)
				if !errors.Is(e, contract.ErrQueryWriteUnknown) || !reflect.DeepEqual(receipt179(t, blocked).Unknown, r.Unknown) {
					t.Fatal("replacement lost original", e)
				}
			}
			actual := nativeDo(t, direct, "GetItem", map[string]any{"TableName": f.Table, "Key": key177(id, "1"), "ConsistentRead": true})
			if !bytes.Contains(actual.Body, []byte("applied")) || writes.Load() != map[bool]int32{true: 0, false: 1}[mode == "readloss"] {
				t.Fatal("native effect or replay", writes.Load())
			}
			mu.Lock()
			native := bytes.Clone(original)
			mu.Unlock()
			saveEvidence(t, f, "native-session179-recovery-"+mode, map[string]any{"first": first.out, "later": later, "native_response": json.RawMessage(native), "independent": actual, "key": key177(id, "1"), "writes": writes.Load(), "no_replay": true, "original_retained": true, "local_aws_authentication_claimed": false})
		})
	}
}

func TestDynamoDBNativeSessionPreconnect(t *testing.T) {
	f := sessionFixture(t)
	for _, mode := range []string{"execute", "cancel", "release", "close"} {
		t.Run(mode, func(t *testing.T) {
			var armed atomic.Bool
			arrived, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var original []byte
			var mu sync.Mutex
			proxy := httptest.NewServer(forward179(t, f, func(_ http.ResponseWriter, r *http.Request, _ []byte, status int, body []byte) bool {
				if r.Header.Get("X-Amz-Target") == "DynamoDB_20120810.ListTables" && armed.CompareAndSwap(true, false) {
					if status != 200 {
						t.Error("native handshake failed")
					}
					mu.Lock()
					original = bytes.Clone(body)
					mu.Unlock()
					close(arrived)
					<-release
				}
				return false
			}))
			defer proxy.Close()
			defer unblock()
			cfg := config(f)
			cfg.Endpoint = proxy.URL
			s := session179(t, 179, cfg, f.Secret, f.Token)
			l := lease179(t, s, 17904)
			other := lease179(t, s, 17905)
			armed.Store(true)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			prepared := make(chan error, 1)
			go func() { prepared <- l.Preconnect(ctx) }()
			await179(t, arrived)
			if e := l.Preconnect(t.Context()); !errors.Is(e, ErrBusy) {
				t.Fatal("duplicate preparation")
			}
			separate, e := other.Execute(t.Context(), "", select179(f, "prepare179_missing"))
			if e != nil {
				t.Fatal("other document blocked by original probe", e)
			}
			executed := make(chan sessionResult179, 1)
			if mode == "execute" {
				go func() {
					out, e := l.Execute(t.Context(), "", select179(f, "prepare179_missing"))
					executed <- sessionResult179{out, e}
				}()
				select {
				case <-executed:
					t.Fatal("did not wait original preconnect")
				case <-time.After(50 * time.Millisecond):
				}
			} else {
				switch mode {
				case "cancel":
					cancel()
				case "release":
					l.Release()
				case "close":
					s.Close()
				}
			}
			if mode == "execute" {
				unblock()
			}
			e = await179(t, prepared)
			if (e == nil) != (mode == "execute") {
				t.Fatal("probe outcome", mode, e)
			}
			var out contract.SQLResult
			if mode == "execute" {
				r := await179(t, executed)
				if r.err != nil || len(receipt179(t, r.out).Current.Receipts) != 1 {
					t.Fatal("waited execution failed", r.err)
				}
				out = r.out
			} else {
				if e = l.(contract.QueryLeaseStatus).CheckQueryLease(); e == nil {
					t.Fatal("cancelled or revoked probe revived")
				}
			}
			unblock()
			mu.Lock()
			native := bytes.Clone(original)
			mu.Unlock()
			saveEvidence(t, f, "native-session179-preconnect-"+mode, map[string]any{"native_response": json.RawMessage(native), "other_document": separate, "execution": out, "original_probe_waited": true, "executor_acknowledged": true})
		})
	}
}

type foreignRecovery179 struct {
	scope    contract.NamespaceRef
	document uint64
}

func (r foreignRecovery179) QueryRecoveryScope() contract.NamespaceRef { return r.scope }
func (r foreignRecovery179) QueryRecoveryDocument() uint64             { return r.document }
func (r foreignRecovery179) QueryRecoveryBlocksWrites() bool           { return true }

func TestDynamoDBNativeSessionCapturedTLS(t *testing.T) {
	f := sessionFixture(t)
	var armed atomic.Bool
	var writes atomic.Int32
	var signatures atomic.Bool
	signatures.Store(true)
	proxy := httptest.NewTLSServer(forward179(t, f, func(w http.ResponseWriter, r *http.Request, _ []byte, status int, _ []byte) bool {
		if !strings.Contains(r.Header.Get("Authorization"), "Credential="+f.AccessKeyID+"/") || !strings.Contains(r.Header.Get("Authorization"), "/us-east-1/dynamodb/aws4_request") || r.Header.Get("X-Amz-Security-Token") != f.Token {
			signatures.Store(false)
		}
		if r.Header.Get("X-Amz-Target") == "DynamoDB_20120810.ExecuteStatement" && armed.CompareAndSwap(true, false) {
			if status != 200 {
				t.Error("native write rejected before TLS loss")
			}
			writes.Add(1)
			drop179(w)
			return true
		}
		return false
	}))
	defer proxy.Close()
	ca := filepath.Join(t.TempDir(), "captured.pem")
	originalCA := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: proxy.Certificate().Raw})
	if e := os.WriteFile(ca, originalCA, 0600); e != nil {
		t.Fatal(e)
	}
	cfg := config(f)
	cfg.Endpoint = proxy.URL
	cfg.TLSMode = "verify-full"
	cfg.CAFile = ca
	s := session179(t, 179, cfg, f.Secret, f.Token)
	l := lease179(t, s, 17906)
	t.Run("captured-before-preconnect", func(t *testing.T) {
		if e := os.WriteFile(ca, []byte("invalid replaced CA"), 0600); e != nil {
			t.Fatal(e)
		}
		if fresh, e := OpenScopedSession(t.Context(), 179, cfg, f.Secret, f.Token); e == nil {
			fresh.Close()
			t.Fatal("new session ignored changed trust")
		}
		if e := l.Preconnect(t.Context()); e != nil {
			t.Fatal("original policy reread file", e)
		}
		if _, e := s.Browse(t.Context(), s.Namespace("")); e != nil {
			t.Fatal("metadata reread file", e)
		}
		replacement, e := l.Replace()
		if e != nil {
			t.Fatal(e)
		}
		l = replacement
		// The parent session owns this lease through the following recovery test.
		if e = l.Preconnect(t.Context()); e != nil {
			t.Fatal("replacement changed trust", e)
		}
		if e = os.WriteFile(ca, originalCA, 0600); e != nil {
			t.Fatal(e)
		}
	})
	armed.Store(true)
	first, e := l.Execute(t.Context(), "", insert179(f, "session179_tls"))
	if !errors.Is(e, contract.ErrSQLSessionLost) || first.Recovery == nil {
		t.Fatal("missing TLS native uncertainty", e)
	}
	t.Run("changed-ca-contents", func(t *testing.T) {
		if e := os.WriteFile(ca, append(append([]byte(nil), originalCA...), []byte("\n")...), 0600); e != nil {
			t.Fatal(e)
		}
		defer os.WriteFile(ca, originalCA, 0600)
		other := session179(t, 179, cfg, f.Secret, f.Token)
		next := lease179(t, other, 17906)
		if e := next.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.Recovery); !errors.Is(e, ErrInvalid) {
			t.Fatal("changed trust fingerprint accepted", e)
		}
	})
	t.Run("opaque-original-evidence", func(t *testing.T) {
		nextSession := session179(t, 179, cfg, f.Secret, f.Token)
		next := lease179(t, nextSession, 17906)
		restore := next.(contract.QueryRecoveryLease)
		for _, foreign := range []contract.QueryRecoveryEvidence{nil, (*queryRecovery)(nil), foreignRecovery179{s.Namespace(""), 17906}} {
			if e := restore.RestoreQueryRecovery(foreign); !errors.Is(e, ErrInvalid) {
				t.Fatal("foreign evidence accepted", e)
			}
		}
		if e := restore.RestoreQueryRecovery(first.Recovery); e != nil {
			t.Fatal(e)
		}
		later, e := next.Execute(t.Context(), "", select179(f, "session179_tls"))
		if e != nil || !reflect.DeepEqual(receipt179(t, later).Unknown, receipt179(t, first).Unknown) {
			t.Fatal("TLS original recovery", e)
		}
		next.Release()
		if e = restore.RestoreQueryRecovery(first.Recovery); !errors.Is(e, contract.ErrRevoked) {
			t.Fatal("released recovery admitted", e)
		}
		if writes.Load() != 1 || !signatures.Load() {
			t.Fatal("original signed request binding changed")
		}
		saveEvidence(t, f, "native-session179-security", map[string]any{"first": first, "later": later, "captured_ca_preserved": true, "wrong_evidence_rejected": true, "signed_headers_present": signatures.Load(), "writes": writes.Load(), "aws_iam_verified": false})
	})
}
