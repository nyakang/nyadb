package nebula

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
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
	p.ID, p.Name, p.Host, p.Port, p.Database, p.Username = 11006, "NebulaGraph 3.8 integration", "127.0.0.1", 9669, fmt.Sprintf("nyadb_it_%d", time.Now().UnixNano()), "root"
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
	meta := raw.(contract.MetadataProvider)
	if _, err := meta.Namespaces(ctx); err != nil {
		t.Fatal("missing default space blocked discovery", err)
	}
	conf := nebula.GetDefaultConf()
	conf.MaxConnPoolSize, conf.MinConnPoolSize = 1, 1
	pool, err := nebula.NewConnectionPool([]nebula.HostAddress{{Host: p.Host, Port: int(p.Port)}}, conf, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	admin, err := pool.GetSession(p.Username, "nebula")
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Release()
	if _, err := executeChecked(admin, "CREATE SPACE "+p.Database+"(partition_num=1, replica_factor=1, vid_type=FIXED_STRING(20))"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := executeChecked(admin, "DROP SPACE "+p.Database); err != nil {
			t.Error(err)
		}
	}()
	// Wait for graphd's asynchronous schema propagation before each write.
	await := func(source string) {
		t.Helper()
		for i := 0; i < 45; i++ {
			if _, err = q.Execute(ctx, p.Database, source); err == nil {
				return
			}
			if ctx.Err() != nil {
				break
			}
			time.Sleep(time.Second)
		}
		t.Fatal(source, err)
	}
	await(`CREATE TAG person(name string NOT NULL COMMENT "full name", age int DEFAULT 7)`)
	await(`CREATE EDGE knows(score int NOT NULL DEFAULT 1)`)
	await(`INSERT VERTEX person(name, age) VALUES "p1":("alice", 42), "p2":("bob", 27)`)
	await(`INSERT EDGE knows(score) VALUES "p1"->"p2"@1:(4), "p1"->"p2"@2:(5)`)
	result, err := q.Execute(ctx, p.Database, `FETCH PROP ON person "p1" YIELD person.name AS name, person.age AS age`)
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != "alice" {
		t.Fatalf("Nebula query result=%+v err=%v", result, err)
	}
	graphLease, ok := q.(contract.GraphQueryLease)
	if !ok {
		t.Fatal("Nebula query lease does not expose graph results")
	}
	graph, err := graphLease.ExecuteGraph(ctx, contract.GraphQueryRequest{Query: `FETCH PROP ON person "p1" YIELD person.name AS name`, Database: p.Database, Mode: "read"})
	if err != nil || len(graph.Rows) != 1 || len(graph.Rows[0]) != 1 || graph.Rows[0][0].Kind != "string" || graph.Rows[0][0].Text != "alice" {
		t.Fatalf("Nebula graph result=%+v err=%v", graph, err)
	}
	namespaces, err := meta.Namespaces(ctx)
	if err != nil || len(namespaces) == 0 {
		t.Fatalf("Nebula namespaces=%+v err=%v", namespaces, err)
	}
	objects, err := meta.Browse(ctx, contract.NamespaceRef{ProfileID: p.ID, Catalog: p.Database})
	if err != nil || len(objects) == 0 {
		t.Fatalf("Nebula objects=%+v err=%v", objects, err)
	}
	if len(objects) != 2 {
		t.Fatalf("expected tag and edge: %+v", objects)
	}
	for _, object := range objects {
		structure, err := meta.TableMetadata(ctx, object.Ref)
		if err != nil || structure.Object != object.Ref || !strings.Contains(structure.Definition, "CREATE "+strings.ToUpper(object.Ref.Kind)) {
			t.Fatalf("source: %+v %v", structure, err)
		}
		switch object.Ref.Name {
		case "person":
			if object.Ref.Kind != "tag" || len(structure.Columns) != 2 || structure.Columns[0].Nullable || structure.Columns[0].Comment != "full name" || structure.Columns[0].Default != nil || !structure.Columns[1].Nullable || structure.Columns[1].Default == nil || *structure.Columns[1].Default != "7" {
				t.Fatalf("tag columns: %+v", structure.Columns)
			}
		case "knows":
			if object.Ref.Kind != "edge" || len(structure.Columns) != 1 || structure.Columns[0].Name != "score" || structure.Columns[0].Nullable {
				t.Fatalf("edge columns: %+v", structure.Columns)
			}
		default:
			t.Fatalf("unexpected object: %+v", object)
		}
	}
	bad := objects[0].Ref
	bad.Kind = "table"
	if _, err := meta.TableMetadata(ctx, bad); !errors.Is(err, connections.ErrInvalid) {
		t.Fatal("accepted non-graph object", err)
	}
	edges, err := graphLease.ExecuteGraph(ctx, contract.GraphQueryRequest{Database: p.Database, Query: `FETCH PROP ON knows "p1"->"p2"@1, "p1"->"p2"@2 YIELD edge AS e`})
	if err != nil || len(edges.Rows) != 2 {
		t.Fatalf("parallel edges %+v %v", edges, err)
	}
	first, second := edges.Rows[0][0].Relationship, edges.Rows[1][0].Relationship
	if first == nil || second == nil || first.ElementID == second.ElementID || len(first.Properties) != 1 || first.Properties[0].Name != "score" || len(second.Properties) != 1 || first.Properties[0].Value.Text == second.Properties[0].Value.Text {
		t.Fatalf("missing edge rank or properties: %+v %+v", first, second)
	}
	if _, err := q.ExecuteStream(ctx, p.Database, "SHOW TAGS", nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("nil sink", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := OpenSession(ctx, p, "nebula")
	if err != nil {
		t.Fatal("explicit recovery failed: ", err)
	}
	defer recovered.Close()
	lease, err := recovered.(contract.QueryProvider).ReserveQuery(uint64(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	result, err = lease.Execute(ctx, "", `FETCH PROP ON person "p1" YIELD person.name AS name`)
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 || result.Sets[0].Rows[0][0].Text != "alice" {
		t.Fatalf("recovery lost vertex: %+v %v", result, err)
	}
	if _, err = q.Execute(ctx, p.Database, "SHOW TAGS"); !errors.Is(err, ErrClosed) {
		t.Fatal("original lease survived close", err)
	}
}
