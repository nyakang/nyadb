package milvus

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

func managementFixture(t *testing.T) deploymentFixture {
	t.Helper()
	if os.Getenv("NYADB_MILVUS_MANAGEMENT_IT") != "1" {
		t.Skip("owned native management fixture required")
	}
	return deployment(t)
}
func managementPrepare(t *testing.T, l contract.ObjectManagementLease, action, destination string) contract.ObjectManagementPlan {
	t.Helper()
	o, e := l.Read(t.Context(), destination)
	if e != nil {
		t.Fatal(e)
	}
	p, e := l.Prepare(o, contract.ObjectManagementDraft{Action: action, Destination: destination})
	if e != nil {
		t.Fatal(e)
	}
	return p
}
func managementConfirm(l contract.ObjectManagementLease) contract.ObjectManagementConfirmation {
	return contract.ObjectManagementConfirmation{Name: l.Object().Name, AcceptNonAtomicName: true}
}
func managementLease(t *testing.T, s *Session, o contract.ObjectRef) contract.ObjectManagementLease {
	t.Helper()
	l, e := s.ReserveObjectManagement(o)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	return l
}
func TestMilvusObjectManagementNative(t *testing.T) {
	f := managementFixture(t)
	for _, target := range f.Targets {
		mode := "tls"
		if target.Mode == 2 {
			mode = "mtls"
		}
		cfg := f.config(target.Mode, target.Endpoint)
		admin := deploymentReady(t, cfg, f.Password)
		for _, action := range []string{"rename_collection", "drop_collection", "drop_database"} {
			t.Run(mode+"_"+action, func(t *testing.T) {
				db := "manage172_" + action
				nativeCall(t, admin, "databases/create", map[string]any{"dbName": db})
				cfg := cfg
				cfg.Database = db // Verify must survive dropping its configured DB.
				s := scopedSession(t, 172, cfg, f.Password)
				o := s.Namespace(db).Object("table", "source")
				if action == "drop_database" {
					o = s.Namespace(db).Object("database", db)
				} else {
					createCollection(t, admin, db, "source")
					nativeCall(t, admin, "entities/insert", map[string]any{"dbName": db, "collectionName": "source", "data": []any{map[string]any{"id": 9007199254740993, "vector": []int{1, 0}, "title": "original"}}})
				}
				l := managementLease(t, s, o)
				destination := ""
				if action == "rename_collection" {
					destination = "renamed"
				}
				p := managementPrepare(t, l, action, destination)
				original := p.Preview()
				mutated := p.Preview()
				mutated.Request.Body[0] = '!'
				mutated.Before.Reads[0].Body[0] = '!'
				mutated.Before.ObjectID = "foreign"
				if !reflect.DeepEqual(original, p.Preview()) {
					t.Fatal("mutable preview")
				}
				if _, e := l.Submit(t.Context(), p, contract.ObjectManagementConfirmation{Name: o.Name}); !errors.Is(e, contract.ErrObjectManagementConfirmation) {
					t.Fatal("confirmation", e)
				}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				if _, e := l.Submit(ctx, p, managementConfirm(l)); !errors.Is(e, context.Canceled) {
					t.Fatal("cancel before dispatch", e)
				}
				result, e := l.Submit(t.Context(), p, managementConfirm(l))
				if e != nil || result.State != "completed" || !result.ReceiptConfirmed || !result.Receipt.ResponseComplete {
					t.Fatal("native operation", result.State, e)
				}
				verified, e := l.Verify(t.Context())
				if e != nil || !verified.HasVerification || !verified.Matched || !reflect.DeepEqual(result.Receipt, verified.Receipt) || verified.State != result.State {
					t.Fatal("native verification", e, verified)
				}
				if _, e = l.Submit(t.Context(), p, managementConfirm(l)); !errors.Is(e, contract.ErrObjectManagementSettled) {
					t.Fatal("replay", e)
				}
				if _, e = l.Read(t.Context(), destination); !errors.Is(e, contract.ErrObjectManagementSettled) {
					t.Fatal("read unlocked replay", e)
				}
				if action == "rename_collection" {
					if verified.Verification.DestinationID != original.Before.ObjectID {
						t.Fatal("rename changed identity")
					}
					nativeCall(t, admin, "entities/query", map[string]any{"dbName": db, "collectionName": "renamed", "filter": "", "outputFields": []string{"*"}, "limit": 10, "consistencyLevel": "Strong"})
				}
				deploymentEvidence(t, f, "management172-"+mode+"-"+action, verified)
			})
		}
	}
}

func TestMilvusObjectManagementNativeGuards(t *testing.T) {
	f := managementFixture(t)
	cfg := f.config(f.Targets[0].Mode, f.Targets[0].Endpoint)
	admin := deploymentReady(t, cfg, f.Password)
	for _, mode := range []string{"foreign_lease", "foreign_session", "stale_read", "changed_destination", "collection_recreated", "database_recreated", "destination_created", "database_nonempty", "default_database", "same_name"} {
		t.Run(mode, func(t *testing.T) {
			db := "guard172_" + mode
			nativeCall(t, admin, "databases/create", map[string]any{"dbName": db})
			s := scopedSession(t, 172, cfg, f.Password)
			o := s.Namespace(db).Object("table", "source")
			database := mode == "database_recreated" || mode == "database_nonempty"
			if database {
				o = s.Namespace(db).Object("database", db)
			} else {
				createCollection(t, admin, db, "source")
			}
			if mode == "default_database" {
				_, e := s.ReserveObjectManagement(s.Namespace("default").Object("database", "default"))
				if !errors.Is(e, contract.ErrUnsupported) {
					t.Fatal("default drop", e)
				}
				return
			}
			l := managementLease(t, s, o)
			action, destination := "rename_collection", "renamed"
			if database {
				action, destination = "drop_database", ""
			}
			observation, e := l.Read(t.Context(), destination)
			if e != nil {
				t.Fatal(e)
			}
			snapshot := observation.Snapshot()
			snapshot.DatabaseID = "tampered"
			snapshot.Reads[0].Body[0] = '!'
			if observation.Snapshot().DatabaseID == "tampered" {
				t.Fatal("mutable observation")
			}
			draft := contract.ObjectManagementDraft{Action: action, Destination: destination}
			switch mode {
			case "foreign_lease", "foreign_session":
				original := s
				if mode == "foreign_session" {
					original = scopedSession(t, 173, cfg, f.Password)
					o = original.Namespace(db).Object("table", "source")
				}
				foreign := managementLease(t, original, o)
				if _, e = foreign.Prepare(observation, draft); !errors.Is(e, contract.ErrObjectManagementChanged) {
					t.Fatal("foreign observation", e)
				}
				p := managementPrepare(t, l, action, destination)
				if _, e = foreign.Submit(t.Context(), p, managementConfirm(foreign)); !errors.Is(e, contract.ErrObjectManagementChanged) {
					t.Fatal("foreign plan", e)
				}
				return
			case "stale_read":
				if _, e = l.Read(t.Context(), destination); e != nil {
					t.Fatal(e)
				}
				if _, e = l.Prepare(observation, draft); !errors.Is(e, contract.ErrObjectManagementChanged) {
					t.Fatal("stale observation", e)
				}
				return
			case "changed_destination":
				draft.Destination = "different"
				if _, e = l.Prepare(observation, draft); !errors.Is(e, contract.ErrObjectManagementChanged) {
					t.Fatal("changed destination", e)
				}
				return
			case "same_name":
				if _, e = l.Read(t.Context(), "source"); !errors.Is(e, ErrInvalid) {
					t.Fatal("same-name read", e)
				}
				return
			}
			p, e := l.Prepare(observation, draft)
			if e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "collection_recreated":
				nativeCall(t, admin, "collections/drop", map[string]any{"dbName": db, "collectionName": "source"})
				createCollection(t, admin, db, "source")
			case "database_recreated":
				nativeCall(t, admin, "databases/drop", map[string]any{"dbName": db})
				nativeCall(t, admin, "databases/create", map[string]any{"dbName": db})
			case "destination_created":
				createCollection(t, admin, db, destination)
			case "database_nonempty":
				createCollection(t, admin, db, "new_member")
			}
			result, e := l.Submit(t.Context(), p, managementConfirm(l))
			if !errors.Is(e, contract.ErrObjectManagementChanged) || result.State != "not_submitted" || result.Receipt.Submitted {
				t.Fatal("changed preflight wrote", e, result)
			}
			verification, e := l.Verify(t.Context())
			if e != nil || verification.Matched || verification.State != "not_submitted" {
				t.Fatal("changed state fabricated completion", e)
			}
			deploymentEvidence(t, f, "management172-guard-"+mode, verification)
		})
	}
}
