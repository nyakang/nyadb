package localdb

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func decodeWeaviateSavedOptions(p *connections.Profile, raw string) error {
	var envelope engineOptionsEnvelope
	var fields map[string]json.RawMessage
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if raw == "" || len(raw) > 128<<10 || !uniqueNativeAuthOptionsJSON(raw) || d.Decode(&envelope) != nil || d.Decode(new(any)) != io.EOF || json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || envelope.Version != 1 || envelope.Kind != connections.Weaviate || envelope.Weaviate == nil || envelope.Weaviate.Version != 1 || fields["version"] == nil || fields["kind"] == nil || fields["weaviate"] == nil {
		return connections.ErrInvalid
	}
	p.WeaviateOptions = *envelope.Weaviate
	checked, e := connections.NormalizeProfile(*p)
	*p = checked
	return e
}
