package nebula

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	nebula "github.com/vesoft-inc/nebula-go/v3"
)

func TestNebulaGraph38RealQueryMetadataAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_NEBULA_IT") != "1" {
		t.Skip("requires explicit disposable NebulaGraph 3.8 cluster")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	p, _ := connections.Defaults(connections.NebulaGraph)
	p.ID, p.Name, p.Host, p.Port, p.Database, p.Username = 11006, "NebulaGraph 3.8 integration", "127.0.0.1", 9669, "nyadb_nebula_it", "root"
	raw, err := OpenSession(ctx, p, "nebula")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	q, err := raw.(contract.QueryProvider).ReserveQuery(uint64(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	// Keep the disposable fixture self-contained. Space creation must happen
	// outside the selected-space session because graphd rejects USE before the
	// space exists. The product session below performs all query and metadata
	// assertions against the freshly created space.
	bootstrapConf := nebula.GetDefaultConf()
	bootstrapConf.MaxConnPoolSize, bootstrapConf.MinConnPoolSize = 1, 1
	bootstrapPool, err := nebula.NewConnectionPool([]nebula.HostAddress{{Host: "127.0.0.1", Port: 9669}}, bootstrapConf, nil)
	if err != nil {
		t.Fatal("create Nebula bootstrap pool: ", err)
	}
	bootstrapSession, err := bootstrapPool.GetSession("root", "nebula")
	if err != nil {
		bootstrapPool.Close()
		t.Fatal("open Nebula bootstrap session: ", err)
	}
	var createResult *nebula.ResultSet
	var createErr error
	for attempt := 0; attempt < 30; attempt++ {
		createResult, createErr = bootstrapSession.Execute(`CREATE SPACE IF NOT EXISTS nyadb_nebula_it(partition_num=1, replica_factor=1, vid_type=FIXED_STRING(20))`)
		if createErr == nil && createResult != nil && createResult.IsSucceed() {
			break
		}
		time.Sleep(time.Second)
	}
	if createErr != nil || createResult == nil || !createResult.IsSucceed() {
		bootstrapSession.Release()
		bootstrapPool.Close()
		message := ""
		if createResult != nil {
			message = createResult.GetErrorMsg()
		}
		t.Fatalf("create Nebula space: result=%v message=%s err=%v", createResult, message, createErr)
	}
	bootstrapSession.Release()
	bootstrapPool.Close()
	var tagErr error
	for attempt := 0; attempt < 30; attempt++ {
		if _, tagErr = q.Execute(ctx, p.Database, `CREATE TAG IF NOT EXISTS person(name string, age int)`); tagErr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if tagErr != nil {
		t.Fatal("create Nebula tag: ", tagErr)
	}
	var insertErr error
	for attempt := 0; attempt < 30; attempt++ {
		if _, insertErr = q.Execute(ctx, p.Database, `INSERT VERTEX person(name, age) VALUES "p1":("alice", 42)`); insertErr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if insertErr != nil {
		t.Fatal("insert Nebula vertex: ", insertErr)
	}
	result, err := q.Execute(ctx, p.Database, `FETCH PROP ON person "p1" YIELD person.name AS name, person.age AS age`)
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != "alice" {
		t.Fatalf("Nebula query result=%+v err=%v", result, err)
	}
	graphLease, ok := q.(contract.GraphQueryLease)
	if !ok {
		t.Fatal("Nebula query lease does not expose graph results")
	}
	graph, err := graphLease.ExecuteGraph(ctx, contract.GraphQueryRequest{Query: `FETCH PROP ON person "p1" YIELD person.name AS name`, Database: p.Database, Mode: "read"})
	if err != nil || len(graph.Rows) != 1 || len(graph.Rows[0]) != 1 || graph.Rows[0][0].Kind != "text" || graph.Rows[0][0].Text != "alice" {
		t.Fatalf("Nebula graph result=%+v err=%v", graph, err)
	}
	meta := raw.(contract.MetadataProvider)
	namespaces, err := meta.Namespaces(ctx)
	if err != nil || len(namespaces) == 0 {
		t.Fatalf("Nebula namespaces=%+v err=%v", namespaces, err)
	}
	objects, err := meta.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database})
	if err != nil || len(objects) == 0 {
		t.Fatalf("Nebula objects=%+v err=%v", objects, err)
	}
	found := false
	for _, object := range objects {
		if object.Ref.Name == "person" && object.Ref.Kind == "tag" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Nebula tag missing from metadata: %+v", objects)
	}
	structure, err := meta.TableMetadata(ctx, contract.ObjectRef{ProfileID: p.ID, Catalog: p.Database, Kind: "tag", Name: "person"})
	if err != nil || len(structure.Columns) != 2 {
		t.Fatalf("Nebula structure=%+v err=%v", structure, err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := OpenSession(ctx, p, "nebula")
	if err != nil {
		t.Fatal("explicit recovery failed: ", err)
	}
	defer recovered.Close()
}

func TestNebulaProductAliasRealQueryMetadataAndRecovery(t *testing.T) {
	if os.Getenv("NYADB_NEBULA_IT") != "1" {
		t.Skip("requires explicit disposable NebulaGraph 3.8 cluster")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	space := "nyadb_nebula_alias_it"
	p, _ := connections.Defaults(connections.Nebula)
	p.ID, p.Name, p.Host, p.Port, p.Database, p.Username = 11007, "Nebula alias integration", "127.0.0.1", 9669, space, "root"
	raw, err := OpenSession(ctx, p, "nebula")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if p.Kind != connections.Nebula || !p.Kind.IsNebula() {
		t.Fatalf("alias identity changed: %q", p.Kind)
	}
	bootstrapConf := nebula.GetDefaultConf()
	bootstrapConf.MaxConnPoolSize, bootstrapConf.MinConnPoolSize = 1, 1
	bootstrapPool, err := nebula.NewConnectionPool([]nebula.HostAddress{{Host: p.Host, Port: int(p.Port)}}, bootstrapConf, nil)
	if err != nil {
		t.Fatal(err)
	}
	bootstrapSession, err := bootstrapPool.GetSession(p.Username, "nebula")
	if err != nil {
		bootstrapPool.Close()
		t.Fatal(err)
	}
	defer func() {
		_, _ = bootstrapSession.Execute("DROP SPACE IF EXISTS " + space)
		bootstrapSession.Release()
		bootstrapPool.Close()
	}()
	created, err := bootstrapSession.Execute("CREATE SPACE IF NOT EXISTS " + space + "(partition_num=1, replica_factor=1, vid_type=FIXED_STRING(20))")
	if err != nil || created == nil || !created.IsSucceed() {
		t.Fatalf("create alias space result=%v err=%v", created, err)
	}
	q, err := raw.(contract.QueryProvider).ReserveQuery(uint64(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer q.Release()
	var tagErr error
	for attempt := 0; attempt < 30; attempt++ {
		if _, tagErr = q.Execute(ctx, space, `CREATE TAG IF NOT EXISTS person(name string)`); tagErr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if tagErr != nil {
		t.Fatal(tagErr)
	}
	var insertErr error
	for attempt := 0; attempt < 30; attempt++ {
		if _, insertErr = q.Execute(ctx, space, `INSERT VERTEX person(name) VALUES "p1":("alias")`); insertErr == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if insertErr != nil {
		t.Fatal(insertErr)
	}
	result, err := q.Execute(ctx, space, `FETCH PROP ON person "p1" YIELD person.name AS name`)
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != "alias" {
		t.Fatalf("alias query result=%+v err=%v", result, err)
	}
	meta := raw.(contract.MetadataProvider)
	objects, err := meta.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: space})
	if err != nil || len(objects) == 0 {
		t.Fatalf("alias metadata=%+v err=%v", objects, err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := OpenSession(ctx, p, "nebula")
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	lease, err := recovered.(contract.QueryProvider).ReserveQuery(uint64(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	result, err = lease.Execute(ctx, space, `FETCH PROP ON person "p1" YIELD person.name AS name`)
	lease.Release()
	if err != nil || len(result.Sets) != 1 || result.Sets[0].Rows[0][0].Text != "alias" {
		t.Fatalf("alias recovery result=%+v err=%v", result, err)
	}
}
