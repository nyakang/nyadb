package localdb

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestInfluxDBSavedModesReopenWithoutCredentials(t *testing.T) {
	store, path, db := openStore(t)
	ctx := context.Background()
	profiles := []connections.Profile{}
	for _, uri := range []string{
		"influxdb://localhost/proxy?database=original",
		"influxdb://researcher:private-basic@localhost/proxy?database=original&trace=original",
		"influxdb://localhost/proxy?version=2&bucket=original&org=original+org&token=private-token",
		"influxdb://localhost/proxy?version=2&language=influxql&db=mapped&org=original+org&token=private-token&sslmode=verify-full&ca_file=ca.pem&server_name=influx.native",
	} {
		imported, err := connections.ParseInfluxDBURI(uri)
		if err != nil {
			t.Fatal(err)
		}
		imported.Profile.Name += strconv.Itoa(len(profiles))
		p, err := store.Create(ctx, imported.Profile)
		if err != nil {
			t.Fatal(err)
		}
		var raw string
		if err = db.QueryRow("SELECT mysql_advanced_json FROM connection_profiles WHERE id=?", p.ID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, "private-") {
			t.Fatal("credential entered persisted profile")
		}
		profiles = append(profiles, p)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store = NewProfileStore(db)
	for _, p := range profiles {
		got, err := store.Get(ctx, p.ID)
		if err != nil || got.InfluxDBOptions != p.InfluxDBOptions || got.Database != p.Database || got.Username != p.Username || got.TLSMode != p.TLSMode || got.Host != p.Host || got.Port != p.Port {
			t.Fatal("reopen changed native identity", err)
		}
		before, _ := connections.InfluxDBProfileConfig(p)
		after, err := connections.InfluxDBProfileConfig(got)
		if err != nil || before != after {
			t.Fatal("reopen changed native request configuration", err)
		}
	}
}

func TestInfluxDBSavedEnvelopeRejectsDamagedModes(t *testing.T) {
	store, _, db := openStore(t)
	ctx := context.Background()
	parsed, err := connections.ParseInfluxDBURI("influxdb://localhost/proxy?version=2&org=original&language=influxql&db=mapped&sslmode=verify-full&server_name=influx.native")
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.Create(ctx, parsed.Profile)
	if err != nil {
		t.Fatal(err)
	}
	valid, err := encodeProfileOptions(p)
	if err != nil {
		t.Fatal(err)
	}
	invalid := []string{"", "{}", "null", valid + " {}"}
	for _, replacement := range [][2]string{
		{`"auth":"token"`, `"auth":"token","Auth":"none"`},
		{`"auth":"token"`, `"auth":"token","token":"private"`},
		{`"kind":"influxdb"`, `"kind":"influxdb3"`},
		{`"kind":"influxdb"`, `"kind":"influxdb","influxdb3":{"version":1}`},
		{`"server_version":2`, `"server_version":0`},
		{`"server_version":2`, `"server_version":3`},
		{`"server_version":2`, `"server_version":1`},
		{`"version":1`, `"version":2`},
		{`"language":"influxql"`, `"language":"sql"`},
		{`"request_timeout_seconds":40`, `"request_timeout_seconds":0`},
		{`"server_name":"influx.native"`, `"server_name":"\ud800"`},
	} {
		raw := strings.Replace(valid, replacement[0], replacement[1], 1)
		if raw == valid {
			t.Fatal("invalid test input did not match")
		}
		invalid = append(invalid, raw)
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal([]byte(valid), &envelope) != nil {
		t.Fatal("invalid fixture")
	}
	var options map[string]json.RawMessage
	if json.Unmarshal(envelope["influxdb"], &options) != nil {
		t.Fatal("invalid options fixture")
	}
	for key := range options {
		for _, mode := range []string{"null", "case", "missing"} {
			if mode == "missing" && (key == "organization" || key == "server_name" || key == "api_path") {
				continue
			}
			copy := make(map[string]json.RawMessage)
			for k, v := range options {
				copy[k] = v
			}
			switch mode {
			case "null":
				copy[key] = json.RawMessage("null")
			case "case":
				copy[strings.ToUpper(key)] = copy[key]
				delete(copy, key)
			case "missing":
				delete(copy, key)
			}
			envelope["influxdb"], _ = json.Marshal(copy)
			raw, _ := json.Marshal(envelope)
			invalid = append(invalid, string(raw))
		}
	}
	for _, raw := range invalid {
		before := p
		if decodeInfluxDBSavedOptions(&before, raw) == nil {
			t.Fatal("damaged native settings accepted")
		}
		if !reflect.DeepEqual(before, p) {
			t.Fatal("failed decode altered original profile")
		}
		if _, err = db.Exec("UPDATE connection_profiles SET mysql_advanced_json=? WHERE id=?", raw, p.ID); err != nil {
			t.Fatal(err)
		}
		if _, err = store.Get(ctx, p.ID); err == nil {
			t.Fatal("damaged saved settings accepted")
		}
	}
	for _, kind := range []connections.Kind{connections.PostgreSQL, connections.MySQL, connections.InfluxDB3} {
		other, _ := connections.Defaults(kind)
		other.Name = "foreign-" + string(kind)
		other, err = store.Create(ctx, other)
		if err != nil {
			t.Fatal(err)
		}
		foreign := strings.Replace(valid, `"kind":"influxdb"`, `"kind":"`+string(kind)+`"`, 1)
		if _, err = db.Exec("UPDATE connection_profiles SET mysql_advanced_json=? WHERE id=?", foreign, other.ID); err != nil {
			t.Fatal(err)
		}
		if _, err = store.Get(ctx, other.ID); err == nil {
			t.Fatal("foreign engine accepted native InfluxDB options")
		}
	}
}
