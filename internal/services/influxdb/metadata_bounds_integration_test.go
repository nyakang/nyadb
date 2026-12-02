package influxdb

import (
	"context"
	"slices"
	"testing"

	"github.com/nyakang/nyadb/internal/db/contract"
)

// This fixture includes measurements whose only point is before the epoch,
// after now, or exactly at either native time bound. Mixed has separate field
// and tag names in each era, so discovering its name alone is insufficient.
func TestNativeInfluxMetadataTimeBounds(t *testing.T) {
	fixture := native(t)
	ctx := context.Background()
	eras := []string{"min", "pre_epoch", "future", "near_max", "max"}
	for _, cfg := range fixture.Cases {
		languages := []string{InfluxQL}
		if cfg.Config.Version == 2 {
			languages = append(languages, Flux)
		}
		for _, language := range languages {
			t.Run(cfg.Name+"-"+language, func(t *testing.T) {
				c := openNative(t, cfg)
				s := sessionNative(t, cfg, 155, language)
				catalog := cfg.Database
				if language == Flux {
					catalog = cfg.Config.Database
				}
				ns := s.Namespace(catalog)
				objects, err := s.Browse(ctx, ns)
				if err != nil {
					t.Fatal(err)
				}
				var names []string
				for _, o := range objects {
					if o.Ref != ns.Object("table", o.Name) {
						t.Fatal("metadata escaped original namespace")
					}
					names = append(names, o.Name)
				}
				type observation struct {
					Columns   []Column
					Receipts  []Receipt
					Structure *contract.TableStructure
				}
				observations := map[string]observation{}
				for _, era := range append(slices.Clone(eras), "mixed") {
					measurement := "schema155_" + era
					if !slices.Contains(names, measurement) {
						t.Fatalf("time-scoped metadata omitted %s", measurement)
					}
					columns, receipts, err := c.columns(ctx, catalog, measurement, language == Flux)
					if err != nil || len(receipts) != 2 {
						t.Fatal("native column discovery", err)
					}
					structure, err := s.TableMetadata(ctx, ns.Object("table", measurement))
					if err != nil || structure.Object != ns.Object("table", measurement) || structure.Editable || len(structure.Columns) != len(columns) {
						t.Fatal("qualified metadata projection", err)
					}
					roles := map[string]string{}
					for i, col := range columns {
						roles[col.Name] = col.Role
						if structure.Columns[i].Name != col.Name || structure.Columns[i].Key != "" || structure.Columns[i].Extra != "influxdb:"+col.Role {
							t.Fatal("native roles or nonunique identity changed")
						}
					}
					expected := []string{era}
					if era == "mixed" {
						expected = eras
					}
					for _, name := range expected {
						if roles["tag_"+name] != "tag" || roles["field_"+name] != "field" {
							t.Fatalf("time-scoped columns omitted %s", name)
						}
					}
					if len(columns) != 1+2*len(expected) {
						t.Fatal("invented or omitted columns")
					}
					observations[measurement] = observation{columns, receipts, structure}
				}
				// Public client metadata chooses the configured server version;
				// session metadata above independently captures its query language.
				clientNames, receipt, err := c.Measurements(ctx, cfg.Config.Database)
				if err != nil {
					t.Fatal(err)
				}
				for name := range observations {
					if !slices.Contains(clientNames, name) {
						t.Fatal("client metadata omitted boundary measurement")
					}
				}
				evidence(t, fixture.Evidence, cfg.Name+"-metadata155-"+language, struct {
					Namespace     contract.NamespaceRef
					Objects       []contract.DBObject
					Observations  map[string]observation
					ClientNames   []string
					ClientReceipt Receipt
				}{ns, objects, observations, clientNames, receipt})
			})
		}
	}
}

// Native schema indexes and native point reads have different upper-bound
// semantics on the pinned 2.7.12 server. Keep this explicit until a data
// provider has a verified complete strategy; an empty Flux result is not proof
// that a measurement whose only point is MaxNanoTime is empty.
func TestNativeFluxStorageUpperBound(t *testing.T) {
	fixture := native(t)
	ctx := context.Background()
	for _, cfg := range fixture.Cases {
		if cfg.Config.Version != 2 {
			continue
		}
		t.Run(cfg.Name, func(t *testing.T) {
			c := openNative(t, cfg)
			query := `from(bucket:` + fluxString(cfg.Config.Database) + `) |> range(` + fluxSchemaTimeArguments + `) |> filter(fn:(r)=>r._measurement=="schema155_max")`
			stored, receipt, err := c.Flux(ctx, query)
			if err != nil || len(stored.Tables) != 0 || !receipt.ResponseComplete {
				t.Fatal("pinned native storage boundary changed; reassess data read strategy", err)
			}
			memory, memoryReceipt, err := c.Flux(ctx, `import "array"
array.from(rows:[{_time:time(v:9223372036854775806),_value:1}]) |> range(`+fluxSchemaTimeArguments+`)`)
			if err != nil || len(memory.Tables) != 1 || len(memory.Tables[0].Rows) != 1 {
				t.Fatal("in-memory range unexpectedly lost maximum timestamp", err)
			}
			original, originalReceipt, err := c.InfluxQL(ctx, cfg.Database, `SELECT * FROM "schema155_max"`)
			if err != nil || len(original.Statements) != 1 || len(original.Statements[0].Series) != 1 || len(original.Statements[0].Series[0].Values) != 1 {
				t.Fatal("maximum timestamp not stored", err)
			}
			evidence(t, fixture.Evidence, cfg.Name+"-storage-boundary155", struct {
				Stored          FluxResult
				StoredReceipt   Receipt
				Memory          FluxResult
				MemoryReceipt   Receipt
				Original        InfluxQLResult
				OriginalReceipt Receipt
			}{stored, receipt, memory, memoryReceipt, original, originalReceipt})
		})
	}
}
