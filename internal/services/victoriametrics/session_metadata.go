package victoriametrics

import (
	"context"
	"github.com/nyakang/nyadb/internal/db/contract"
	"slices"
	"strconv"
)

func (s *Session) metadataClient(ctx context.Context) (*Client, context.Context, func(), error) {
	ctx, done, e := s.request(ctx)
	if e != nil {
		return nil, nil, nil, e
	}
	c, e := s.open(ctx)
	if e != nil {
		done()
		return nil, nil, nil, e
	}
	return c, ctx, func() { c.Close(); done() }, nil
}
func (s *Session) Namespaces(ctx context.Context) ([]contract.Namespace, error) {
	_, _, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	return []contract.Namespace{{Ref: s.namespace(), Label: "metrics"}}, nil
}
func (s *Session) Browse(ctx context.Context, n contract.NamespaceRef) ([]contract.DBObject, error) {
	if e := s.checkNamespace(n); e != nil {
		return nil, e
	}
	c, ctx, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	names, _, e := c.Metrics(ctx)
	if e != nil {
		return nil, e
	}
	if len(names) > 4096 {
		return nil, ErrBounds
	}
	out := make([]contract.DBObject, len(names))
	for i, name := range names {
		out[i] = contract.DBObject{Ref: n.Object("metric", name), Name: name, Kind: "指标", Engine: "VictoriaMetrics"}
	}
	return out, nil
}
func (s *Session) TableMetadata(ctx context.Context, o contract.ObjectRef) (*contract.TableStructure, error) {
	if e := s.checkNamespace(o.Namespace()); e != nil {
		return nil, e
	}
	if o.Kind != "metric" {
		return nil, contract.ErrUnsupported
	}
	if _, e := MetricSelector(o.Name); e != nil {
		return nil, e
	}
	c, ctx, done, e := s.metadataClient(ctx)
	if e != nil {
		return nil, e
	}
	defer done()
	series, _, e := c.Series(ctx, o.Name)
	if e != nil {
		return nil, e
	}
	labels := map[string]bool{}
	for _, s := range series {
		for k := range s {
			if k != "__name__" {
				labels[k] = true
			}
		}
	}
	if len(labels) > 256 {
		return nil, ErrBounds
	}
	ordered := make([]string, 0, len(labels))
	for k := range labels {
		ordered = append(ordered, k)
	}
	slices.Sort(ordered)
	unique := func(preferred, fallback string) string {
		name := preferred
		if labels[name] {
			name = fallback
		}
		for i := 2; labels[name]; i++ {
			name = fallback + "_" + strconv.Itoa(i)
		}
		labels[name] = true
		return name
	}
	columns := []contract.StructureColumn{{Name: unique("timestamp", "sample_timestamp"), Type: "unix_seconds", DataType: "unix_seconds", ValueKind: contract.Decimal}, {Name: unique("value", "sample_value"), Type: "sample_text", DataType: "sample_text", ValueKind: contract.Text}, {Name: unique("metric", "metric_name"), Type: "metric_name", DataType: "metric_name", ValueKind: contract.Text}}
	for _, name := range ordered {
		columns = append(columns, contract.StructureColumn{Name: name, Type: "label", DataType: "label", ValueKind: contract.Text, Nullable: true})
	}
	for i := range columns {
		columns[i].Position = int64(i + 1)
	}
	return &contract.TableStructure{Object: o, Database: "metrics", Name: o.Name, Kind: "metric", Engine: "VictoriaMetrics", Columns: columns}, nil
}
