package localdb

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func decodeManticoreSavedOptions(p *connections.Profile, raw string) error {
	var value engineOptionsEnvelope
	var fields map[string]json.RawMessage
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if raw == "" || len(raw) > 128<<10 || !uniqueNativeAuthOptionsJSON(raw) || d.Decode(&value) != nil || d.Decode(new(any)) != io.EOF ||
		json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || fields["version"] == nil || fields["kind"] == nil || fields["manticoresearch"] == nil ||
		value.Version != 1 || value.Kind != p.Kind || value.Manticore == nil || value.Manticore.Version != 1 {
		return connections.ErrInvalid
	}
	p.ManticoreOptions = *value.Manticore
	checked, err := connections.NormalizeProfile(*p)
	*p = checked
	return err
}
