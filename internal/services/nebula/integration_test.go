package nebula

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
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
