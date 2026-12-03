package milvus

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func scopedSession(t *testing.T, profile int64, cfg connections.MilvusConfig, password string) *Session {
	t.Helper()
	s, e := OpenScopedSession(context.Background(), profile, cfg, password)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func leaseFor(t *testing.T, s *Session, document uint64) contract.QueryLease {
	t.Helper()
	l, e := s.ReserveQuery(document)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(l.Release)
	return l
}
func sourceFor(op string, v any) string {
	r := request(op, v)
	return "POST " + r.Path + "\n" + string(r.Body)
}
func receiptFor(t *testing.T, out contract.SQLResult) queryReceipt {
	t.Helper()
	var r queryReceipt
	if json.Unmarshal([]byte(out.NativeJSON), &r) != nil {
		t.Fatal("missing original native result")
	}
	return r
}
func waitNative(t *testing.T, f nativeFixture, name string) {
	t.Helper()
	until := time.Now().Add(20 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(f.Evidence, name)); e == nil {
			return
		}
		if time.Now().After(until) {
			t.Fatal("native request barrier timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func signalNative(t *testing.T, f nativeFixture, name string) {
	t.Helper()
	if e := os.WriteFile(filepath.Join(f.Evidence, name), nil, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestMilvusSessionQualifiedMetadataAndNativeQueries(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	admin := nativeOpen(t, f.config(f.Endpoint), f.Password)
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": "metadata163"})
	createCollection(t, admin, "metadata163", "same163")
	createCollection(t, admin, "default", "same163")
	nativeCall(t, admin, "entities/insert", map[string]any{"dbName": "default", "collectionName": "same163", "data": []any{map[string]any{"id": json.Number("9007199254740993"), "vector": []int{1, 0}, "title": "native; text\nnext"}}})
	cfg := f.config(f.Endpoint)
	cfg.Database = "metadata163"
	s := scopedSession(t, 163, cfg, f.Password)
	t.Run("qualified-metadata", func(t *testing.T) {
		ns, e := s.Namespaces(ctx)
		if e != nil {
			t.Fatal(e)
		}
		found := false
		for _, n := range ns {
			if n.Ref == s.Namespace("metadata163") {
				found = true
			}
		}
		if !found {
			t.Fatal("qualified namespace missing")
		}
		objects, e := s.Browse(ctx, s.Namespace("metadata163"))
		if e != nil || len(objects) != 1 || objects[0].Ref != s.Namespace("metadata163").Object("collection", "same163") {
			t.Fatal("qualified objects", e)
		}
		a, e := s.TableMetadata(ctx, s.Namespace("metadata163").Object("table", "same163"))
		if e != nil {
			t.Fatal(e)
		}
		b, e := s.TableMetadata(ctx, s.Namespace("default").Object("table", "same163"))
		if e != nil || a.Incarnation == b.Incarnation || a.Incarnation == "" || !json.Valid([]byte(a.Definition)) || len(a.Columns) == 0 || a.Editable {
			t.Fatal("native schema identity", e)
		}
		foreign := s.Namespace("metadata163")
		foreign.ProfileID++
		if _, e = s.Browse(ctx, foreign); !errors.Is(e, ErrInvalid) {
			t.Fatal("foreign namespace admitted")
		}
		foreign = s.Namespace("metadata163")
		foreign.Schema = "foreign"
		if _, e = s.TableMetadata(ctx, foreign.Object("table", "same163")); !errors.Is(e, ErrInvalid) {
			t.Fatal("foreign schema admitted")
		}
		evidence(t, f, "session163-metadata", map[string]any{"namespaces": ns, "objects": objects, "named": a, "default": b})
	})
	t.Run("connection-scope-and-exact-cells", func(t *testing.T) {
		l := leaseFor(t, s, 16301)
		if e := l.Preconnect(ctx); e != nil {
			t.Fatal(e)
		}
		if l.(contract.QueryLanguageLease).QueryLanguage() != "milvus" {
			t.Fatal("uncaptured native language")
		}
		if _, ok := l.(contract.QueryFileLease); ok {
			t.Fatal("unsupported SQL file execution published")
		}
		src := sourceFor("entities/query", map[string]any{"dbName": "default", "collectionName": "same163", "filter": "", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
		out, e := l.ExecuteStream(ctx, "metadata163", src, func(_ int, cols []contract.Column, row []contract.Cell) error {
			if len(cols) > 0 {
				cols[0].Name = "mutated"
			}
			if len(row) > 0 {
				row[0].Text = "mutated"
			}
			return nil
		})
		if e != nil || len(out.Sets) < 2 || len(out.Sets[0].Rows) != 1 {
			t.Fatal("native query", e)
		}
		exact, text := false, false
		for i, col := range out.Sets[0].Columns {
			cell := out.Sets[0].Rows[0][i]
			if col.Name == "id" {
				exact = cell.Kind == contract.Integer && cell.Text == "9007199254740993"
			}
			if col.Name == "title" {
				text = cell.Text == "native; text\nnext"
			}
		}
		r := receiptFor(t, out)
		if !exact || !text || r.Namespace.Catalog != "default" || string(r.Current.Request.Body) != strings.SplitN(src, "\n", 2)[1] {
			t.Fatal("original native request/cells changed")
		}
		shorthand, e := l.Execute(ctx, "metadata163", "same163")
		if e != nil || len(shorthand.Sets[0].Rows) != 1 || receiptFor(t, shorthand).Namespace.Catalog != "default" {
			t.Fatal("shorthand rewritten", e)
		}
		absent, e := l.Execute(ctx, "metadata163", sourceFor("collections/describe", map[string]any{"dbName": "default", "collectionName": "absent163"}))
		var business *BusinessError
		if !errors.As(e, &business) || errors.Is(e, contract.ErrSQLSessionLost) || absent.Recovery != nil || !receiptFor(t, absent).Current.ResponseComplete {
			t.Fatal("read rejection retired lease", e)
		}
		evidence(t, f, "session163-query", map[string]any{"original": out, "shorthand": shorthand, "native_read_error": absent})
	})
	t.Run("incomplete-enumeration", func(t *testing.T) {
		fallback := scopedSession(t, 164, f.config(f.Gateway+"/listloss"), f.Password)
		ns, e := fallback.Namespaces(ctx)
		var partial *contract.PartialMetadataError
		if e == nil || len(ns) != 0 || errors.As(e, &partial) {
			t.Fatal("incomplete candidates published")
		}
	})
	t.Run("closed-and-duplicate-leases", func(t *testing.T) {
		local := scopedSession(t, 165, cfg, f.Password)
		l := leaseFor(t, local, 16501)
		if _, e := local.ReserveQuery(16501); !errors.Is(e, ErrInvalid) {
			t.Fatal("duplicate document lease")
		}
		if _, e := local.ReserveQuery(0); !errors.Is(e, ErrInvalid) {
			t.Fatal("zero document lease")
		}
		local.Close()
		local.Close()
		if e := l.Preconnect(ctx); !errors.Is(e, contract.ErrRevoked) {
			t.Fatal("closed session reconnected")
		}
		if _, e := local.ReserveQuery(16502); !errors.Is(e, contract.ErrRevoked) {
			t.Fatal("closed session reserved")
		}
	})
}
func TestMilvusSessionOriginalRecoveryWithoutReplay(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	admin := nativeOpen(t, f.config(f.Endpoint), f.Password)
	nativeCall(t, admin, "databases/create", map[string]any{"dbName": "recovery163"})
	for _, mode := range []string{"loss", "partial", "cancel", "release", "close", "timeout", "redirect", "readloss", "business", "global"} {
		t.Run(mode, func(t *testing.T) {
			name := "session163_" + mode
			createCollection(t, admin, "recovery163", name)
			cfg := f.config(f.Gateway + "/prefix")
			if mode == "timeout" {
				cfg.RequestTimeoutSeconds = 1
			}
			s := scopedSession(t, 163, cfg, f.Password)
			l := leaseFor(t, s, 16302)
			src := sourceFor("entities/upsert", map[string]any{"dbName": "recovery163", "collectionName": name, "data": []any{map[string]any{"id": 17, "vector": []int{1, 0}, "title": "original"}}})
			if mode == "readloss" {
				nativeCall(t, admin, "entities/upsert", map[string]any{"dbName": "recovery163", "collectionName": name, "data": []any{map[string]any{"id": 17, "vector": []int{1, 0}}}})
				src = sourceFor("entities/query", map[string]any{"dbName": "recovery163", "collectionName": name, "filter": "", "limit": 10, "outputFields": []string{"*"}})
			}
			if mode == "business" {
				src = sourceFor("entities/upsert", map[string]any{"dbName": "recovery163", "collectionName": "absent163", "data": []any{map[string]any{"id": 17, "vector": []int{1, 0}}}})
			}
			if mode == "global" {
				src = sourceFor("databases/create", map[string]any{"dbName": "uncertain163"})
			}
			expectedScope := s.Namespace("recovery163")
			if mode == "global" {
				expectedScope = contract.NamespaceRef{ProfileID: s.ProfileID()}
			}

			callctx, cancel := context.WithCancel(ctx)
			defer cancel()
			type result struct {
				out contract.SQLResult
				e   error
			}
			done := make(chan result, 1)
			go func() { out, e := l.Execute(callctx, "wrong_tree_selection", src); done <- result{out, e} }()
			if mode != "business" {
				waitNative(t, f, "fault-started-session163-"+mode+".json")
			}
			if mode == "cancel" || mode == "close" || mode == "release" {
				if _, e := l.Execute(ctx, "", sourceFor("databases/list", map[string]any{})); !errors.Is(e, ErrBusy) {
					t.Fatal("concurrent execution admitted")
				}
				switch mode {
				case "cancel":
					cancel()
				case "close":
					s.Close()
				case "release":
					l.Release()
				}
			}
			var first result
			select {
			case first = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("original executor not acknowledged")
			}
			r := receiptFor(t, first.out)
			if first.e == nil || !errors.Is(first.e, contract.ErrSQLSessionLost) || r.Namespace != expectedScope || !r.Current.Submitted || r.Current.WriteOutcomeUnknown != (mode != "readloss") {
				t.Fatalf("original native outcome %+v %v", r, first.e)
			}
			signalNative(t, f, "fault-release-session163-"+mode)
			if mode != "readloss" && (first.out.Recovery == nil || first.out.Recovery.QueryRecoveryDocument() != 16302 || first.out.Recovery.QueryRecoveryScope() != expectedScope) {
				t.Fatal("missing original scope")
			}
			if mode == "readloss" && first.out.Recovery != nil {
				t.Fatal("read loss invented write")
			}
			original := first.out.NativeJSON
			nextSession := scopedSession(t, 163, cfg, f.Password)
			next := leaseFor(t, nextSession, 16302)
			if first.out.Recovery != nil {
				recovery := first.out.Recovery
				for _, variant := range []string{"profile", "document", "database", "endpoint"} {
					changed := cfg
					profile, doc := int64(163), uint64(16302)
					switch variant {
					case "profile":
						profile++
					case "document":
						doc++
					case "database":
						changed.Database = "recovery163"
					case "endpoint":
						changed.Endpoint = f.Endpoint
					}
					other := scopedSession(t, profile, changed, f.Password)
					lease := leaseFor(t, other, doc)
					if e := lease.(contract.QueryRecoveryLease).RestoreQueryRecovery(recovery); !errors.Is(e, ErrInvalid) {
						t.Fatal("foreign recovery accepted", variant, e)
					}
					other.Close()
				}
				if e := next.(contract.QueryRecoveryLease).RestoreQueryRecovery(recovery); e != nil {
					t.Fatal(e)
				}
				if e := next.(contract.QueryRecoveryLease).RestoreQueryRecovery(recovery); e != nil {
					t.Fatal("idempotent restore", e)
				}
			}
			if e := next.Preconnect(ctx); e != nil {
				t.Fatal(e)
			}
			readSource := sourceFor("entities/query", map[string]any{"dbName": "recovery163", "collectionName": name, "filter": "id == 17", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
			// Use a fresh name for readloss so this explicit read does not hit the same injected read fault.
			if mode == "readloss" {
				readSource = sourceFor("collections/list", map[string]any{"dbName": "default"})
			}
			later, e := next.Execute(ctx, "default", readSource)
			if e != nil {
				t.Fatal("explicit read recovery", e)
			}
			laterReceipt := receiptFor(t, later)
			if first.out.NativeJSON != original || !reflect.DeepEqual(r.Unknown, laterReceipt.Unknown) {
				t.Fatal("later read replaced original evidence")
			}
			if mode != "readloss" {
				blocked, e := next.Execute(ctx, "", sourceFor("databases/create", map[string]any{"dbName": "replay_forbidden163"}))
				if !errors.Is(e, contract.ErrQueryWriteUnknown) || receiptFor(t, blocked).Current.Submitted || blocked.Steps[0].State != "not_started" {
					t.Fatal("unresolved original write admitted replay", e)
				}
				replacement, e := next.Replace()
				if e != nil {
					t.Fatal(e)
				}
				defer replacement.Release()
				blocked, e = replacement.Execute(ctx, "", src)
				if !errors.Is(e, contract.ErrQueryWriteUnknown) || !reflect.DeepEqual(receiptFor(t, blocked).Unknown, r.Unknown) {
					t.Fatal("replacement discarded original", e)
				}
			}
			direct := nativeCall(t, admin, "entities/query", map[string]any{"dbName": "recovery163", "collectionName": name, "filter": "id == 17", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"})
			count := 1
			if mode == "business" || mode == "global" {
				count = 0
			}
			if len(nativeRows(t, direct)) != count {
				t.Fatal("native write count")
			}
			evidence(t, f, "session163-"+mode, map[string]any{"first": first.out, "later": later, "independent_read": direct, "original_unchanged": first.out.NativeJSON == original})
		})
	}
}
func TestMilvusSessionPreconnectAndExplicitExecution(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	s := scopedSession(t, 166, f.config(f.Gateway+"/prepare"), f.Password)
	l := leaseFor(t, s, 16601)
	signalNative(t, f, "prepare163-arm")
	prepared := make(chan error, 1)
	go func() { prepared <- l.Preconnect(ctx) }()
	waitNative(t, f, "fault-started-prepare.json")
	type result struct {
		out contract.SQLResult
		e   error
	}
	executed := make(chan result, 1)
	go func() {
		out, e := l.Execute(ctx, "ignored", sourceFor("databases/list", map[string]any{}))
		executed <- result{out, e}
	}()
	select {
	case <-executed:
		t.Fatal("execution did not wait for original preparation")
	case <-time.After(100 * time.Millisecond):
	}
	signalNative(t, f, "fault-release-prepare")
	if e := <-prepared; e != nil {
		t.Fatal(e)
	}
	select {
	case r := <-executed:
		if r.e != nil || !receiptFor(t, r.out).Current.ResponseComplete {
			t.Fatal("execution after preconnect", r.e)
		}
		evidence(t, f, "session163-preconnect", r.out)
	case <-time.After(10 * time.Second):
		t.Fatal("waiting execution lost")
	}
}

func TestMilvusSessionCapturedTLSAndCredentialBinding(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()
	admin := nativeOpen(t, f.config(f.Endpoint), f.Password)
	createCollection(t, admin, "default", "session163_security")
	otherSecret := f.Password + "a"
	nativeCall(t, admin, "users/create", map[string]any{"userName": "session163_user", "password": otherSecret})
	nativeCall(t, admin, "users/grant_role", map[string]any{"userName": "session163_user", "roleName": "admin"})
	originalCA, e := os.ReadFile(f.CA)
	if e != nil {
		t.Fatal(e)
	}
	ca := filepath.Join(t.TempDir(), "captured.pem")
	if e = os.WriteFile(ca, originalCA, 0600); e != nil {
		t.Fatal(e)
	}
	cfg := f.config(f.TLS + "/prefix")
	cfg.TLSMode = "verify-full"
	cfg.CAFile = ca
	cfg.ServerName = "milvus.fixture"
	s := scopedSession(t, 167, cfg, f.Password)
	l := leaseFor(t, s, 16701)
	t.Run("captured-ca-before-preconnect", func(t *testing.T) {
		if e := os.WriteFile(ca, []byte("changed invalid CA"), 0600); e != nil {
			t.Fatal(e)
		}
		fresh, e := OpenScopedSession(ctx, 167, cfg, f.Password)
		if e == nil {
			fresh.Close()
			t.Fatal("new session ignored changed CA")
		}
		if e = l.Preconnect(ctx); e != nil {
			t.Fatal("original session did not capture CA", e)
		}
		ns, e := s.Namespaces(ctx)
		if e != nil || len(ns) == 0 {
			t.Fatal("metadata reopened with changed CA", e)
		}
		if e = os.WriteFile(ca, originalCA, 0600); e != nil {
			t.Fatal(e)
		}
	})
	first, e := l.Execute(ctx, "default", sourceFor("entities/upsert", map[string]any{"dbName": "default", "collectionName": "session163_security", "data": []any{map[string]any{"id": 17, "vector": []int{1, 0}}}}))
	if !errors.Is(e, contract.ErrSQLSessionLost) || first.Recovery == nil {
		t.Fatal("TLS original uncertainty missing", e)
	}
	for _, variant := range []string{"tls-policy", "ca-contents", "username-and-password"} {
		t.Run(variant, func(t *testing.T) {
			changed, secret := cfg, f.Password
			switch variant {
			case "tls-policy":
				changed.TLSMode = "require"
				changed.CAFile = ""
				changed.ServerName = ""
			case "ca-contents":
				wrong, e := os.ReadFile(f.WrongCA)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(ca, append(append([]byte(nil), originalCA...), wrong...), 0600); e != nil {
					t.Fatal(e)
				}
				defer os.WriteFile(ca, originalCA, 0600)
			case "username-and-password":
				changed.Username = "session163_user"
				secret = otherSecret
			}
			other, openErr := OpenScopedSession(ctx, 167, changed, secret)
			if variant == "username-and-password" && f.Version == "2.5.10" {
				var native *BusinessError
				if !errors.As(openErr, &native) || native.Code != 65535 {
					if other != nil {
						other.Close()
					}
					t.Fatal("expected recorded native secondary-user metadata failure", openErr)
				}
				evidence(t, f, "session163-native-auth-gap", map[string]any{"version": f.Version, "accepted_secondary_user": false, "native_code": native.Code})
				return
			}
			if openErr != nil {
				t.Fatal(openErr)
			}
			defer other.Close()
			next := leaseFor(t, other, 16701)
			if e := next.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.Recovery); !errors.Is(e, ErrInvalid) {
				t.Fatal("changed original security accepted", e)
			}
		})
	}
	nextSession := scopedSession(t, 167, cfg, f.Password)
	next := leaseFor(t, nextSession, 16701)
	if e := next.(contract.QueryRecoveryLease).RestoreQueryRecovery(first.Recovery); e != nil {
		t.Fatal(e)
	}
	later, e := next.Execute(ctx, "", sourceFor("entities/query", map[string]any{"dbName": "default", "collectionName": "session163_security", "filter": "id == 17", "limit": 10, "outputFields": []string{"*"}, "consistencyLevel": "Strong"}))
	if e != nil || !reflect.DeepEqual(receiptFor(t, first).Unknown, receiptFor(t, later).Unknown) {
		t.Fatal("original TLS recovery", e)
	}
	evidence(t, f, "session163-security", map[string]any{"first": first, "later": later})
}
