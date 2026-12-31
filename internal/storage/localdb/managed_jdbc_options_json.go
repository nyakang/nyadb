package localdb

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func decodeManagedJDBCOptions(p *connections.Profile, raw string) error {
	var value engineOptionsEnvelope
	var fields map[string]json.RawMessage
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if raw == "" || len(raw) > 128<<10 || !uniqueNativeAuthOptionsJSON(raw) || d.Decode(&value) != nil || d.Decode(new(any)) != io.EOF ||
		json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 3 || fields["version"] == nil || fields["kind"] == nil || fields[string(p.Kind)] == nil ||
		value.Version != 1 || value.Kind != p.Kind {
		return connections.ErrInvalid
	}
	switch {
	case p.Kind == connections.Xugu && value.Xugu != nil:
		p.SchemaAgentOptions = *value.Xugu
	case p.Kind == connections.Vastbase && value.Vastbase != nil:
		p.SchemaAgentOptions = *value.Vastbase
	case p.Kind == connections.Cache && value.Cache != nil:
		p.SchemaAgentOptions = *value.Cache
	case p.Kind == connections.UXDB && value.UXDB != nil:
		p.SchemaAgentOptions = *value.UXDB
	case p.Kind == connections.Vertica && value.Vertica != nil:
		p.SchemaAgentOptions = *value.Vertica
	case p.Kind == connections.HighGo && value.HighGo != nil:
		p.SchemaAgentOptions = *value.HighGo
	case p.Kind == connections.GBase8a && value.GBase8a != nil:
		p.SchemaAgentOptions = *value.GBase8a
	case p.Kind == connections.GBase8s && value.GBase8s != nil:
		p.SchemaAgentOptions = *value.GBase8s
	case p.Kind == connections.GBase8c && value.GBase8c != nil:
		p.SchemaAgentOptions = *value.GBase8c
	case p.Kind == connections.Oscar && value.Oscar != nil:
		p.SchemaAgentOptions = *value.Oscar
	case p.Kind == connections.YashanDB && value.YashanDB != nil:
		p.SchemaAgentOptions = *value.YashanDB
	case p.Kind == connections.Kylin && value.Kylin != nil:
		p.KylinOptions = *value.Kylin
	case p.Kind == connections.Phoenix && value.Phoenix != nil:
		p.PhoenixOptions = *value.Phoenix
	case p.Kind == connections.Dremio && value.Dremio != nil:
		p.DremioOptions = *value.Dremio
	case p.Kind == connections.IRIS && value.IRIS != nil:
		p.IRISOptions = *value.IRIS
	default:
		return connections.ErrInvalid
	}
	checked, err := connections.NormalizeProfile(*p)
	*p = checked
	return err
}
