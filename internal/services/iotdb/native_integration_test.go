package iotdb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

// TestNativeIoTDBRoundTrip is intentionally opt-in. It exercises the native
// Thrift client against an owned disposable IoTDB server, rather than a mock.
func TestNativeIoTDBRoundTrip(t *testing.T) {
	if os.Getenv("NYADB_IOTDB_IT") != "1" {
		t.Skip("set NYADB_IOTDB_IT=1 with an owned disposable IoTDB fixture")
	}
	host := getenv("NYADB_IOTDB_HOST", "127.0.0.1")
	port := uint16(atoi(getenv("NYADB_IOTDB_PORT", "6667"), 6667))
	user := getenv("NYADB_IOTDB_USER", "root")
	password := getenv("NYADB_IOTDB_PASSWORD", "root")
	p, err := connections.Defaults(connections.IoTDB)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.Username = 187001, "IoTDB native integration", host, port, user
	p.Database = "root"
	p, err = connections.NormalizeProfile(p)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	session, err := OpenSession(ctx, p, password)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if bad, e := OpenSession(ctx, p, "definitely-wrong-password"); e == nil {
		bad.Close()
		t.Fatal("wrong IoTDB password was accepted")
	} else if strings.Contains(e.Error(), "definitely-wrong-password") {
		t.Fatalf("wrong password leaked in error: %v", e)
	}
	provider := session.(*Session)
	if provider.Capabilities().EditableTables {
		t.Fatal("tree IoTDB session incorrectly advertised editable tables")
	}
	name := "root.nyadb_it_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	device := name + ".device"
	seriesA, seriesB := device+".temperature", device+".ok"
	lease, err := provider.ReserveQuery(187001)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	exec := func(sql string) {
		t.Helper()
		if _, err := lease.Execute(ctx, name, sql); err != nil {
			t.Fatalf("IoTDB %s: %v", sql, err)
		}
	}
	exec("CREATE DATABASE " + name)
	if current, e := provider.Namespaces(ctx); e != nil {
		t.Fatalf("SHOW DATABASES after CREATE DATABASE: %v", e)
	} else if !containsNamespace(current, name) {
		t.Fatalf("CREATE DATABASE was not visible before timeseries creation: %s in %+v", name, current)
	}
	defer func() {
		cleanupSession, e := OpenSession(context.Background(), p, password)
		if e != nil {
			return
		}
		cleanup, e := cleanupSession.(*Session).ReserveQuery(187002)
		if e == nil {
			_, _ = cleanup.Execute(context.Background(), name, "DROP DATABASE "+name)
			cleanup.Release()
		}
		cleanupSession.Close()
	}()
	exec("CREATE TIMESERIES " + seriesA + " WITH DATATYPE=INT32,ENCODING=PLAIN")
	exec("CREATE TIMESERIES " + seriesB + " WITH DATATYPE=BOOLEAN,ENCODING=PLAIN")
	exec("INSERT INTO " + device + "(timestamp,temperature,ok) VALUES(1700000000000,42,true)")
	if explain, err := lease.Execute(ctx, name, "EXPLAIN SELECT * FROM "+device); err != nil || len(explain.Sets) == 0 || len(explain.Sets[0].Rows) == 0 {
		t.Fatalf("tree EXPLAIN mismatch: result=%+v err=%v", explain, err)
	}

	namespaces, err := provider.Namespaces(ctx)
	if err != nil || !containsNamespace(namespaces, name) {
		t.Fatalf("SHOW DATABASES did not expose %s: %v (%v)", name, err, namespaces)
	}
	objects, err := provider.Browse(ctx, provider.Namespace(name))
	if err != nil || len(objects) != 1 || objects[0].Name != device {
		t.Fatalf("device browse mismatch: objects=%+v err=%v", objects, err)
	}
	obj := objects[0].Ref
	structure, err := provider.TableMetadata(ctx, obj)
	if err != nil || len(structure.Columns) != 3 {
		t.Fatalf("table metadata mismatch: structure=%+v err=%v", structure, err)
	}
	if structure.Columns[0].Name != "Time" || structure.Columns[0].ValueKind != contract.DateTime {
		t.Fatalf("timestamp metadata was not preserved: %+v", structure.Columns[0])
	}

	result, err := lease.Execute(ctx, name, "SELECT * FROM "+device+" LIMIT 2")
	if err != nil || len(result.Sets) != 1 || len(result.Sets[0].Rows) != 1 {
		t.Fatalf("query mismatch: result=%+v err=%v", result, err)
	}
	if result.Sets[0].Rows[0][0].Kind != contract.DateTime || result.Sets[0].Rows[0][1].Text != "42" {
		t.Fatalf("typed query values were not retained: %+v", result.Sets[0].Rows[0])
	}
	if _, err := lease.Execute(ctx, name, "SELECT * FROM"); err == nil || errors.Is(err, contract.ErrSQLSessionLost) {
		t.Fatalf("syntax/query error incorrectly retired the lease: %v", err)
	}
	if _, err := lease.Execute(ctx, name, "SELECT * FROM "+device+" LIMIT 1"); err != nil {
		t.Fatalf("lease was not reusable after a statement error: %v", err)
	}

	runtime := provider.DataRuntime()
	page, err := runtime.AdvancedLoader(ctx, p.ID, name, device, contract.DataOptions{Object: obj, Offset: 0, Limit: 10})
	if err != nil || page == nil || len(page.Rows) != 1 || page.Editable == nil || *page.Editable {
		t.Fatalf("data page mismatch: page=%+v err=%v", page, err)
	}
	var exported bytes.Buffer
	if err := runtime.Exporter(ctx, p.ID, name, device, contract.DataOptions{Object: obj}, nil, func(values []contract.DataValue) error { return nil }); err != nil {
		t.Fatalf("row export failed before JSONL: %v object=%+v", err, obj)
	}
	if err := runtime.JSONL(ctx, obj, &exported); err != nil || !strings.Contains(exported.String(), "42") {
		t.Fatalf("JSONL export mismatch: %q err=%v", exported.String(), err)
	}

	if _, err := lease.Execute(ctx, name, "INSERT INTO "+device+"(timestamp,temperature,ok) VALUES(1700000001000,7,false)"); err != nil {
		t.Fatalf("write on read-write profile failed: %v", err)
	}
	readOnly := p
	readOnly.ID++
	readOnly.IoTDBOptions.ReadOnly = true
	roSession, err := OpenSession(ctx, readOnly, password)
	if err != nil {
		t.Fatal(err)
	}
	roLease, err := roSession.(*Session).ReserveQuery(187003)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roLease.Execute(ctx, name, "INSERT INTO "+device+"(timestamp,temperature,ok) VALUES(1700000002000,8,true)"); !errors.Is(err, contract.ErrUnsupported) {
		t.Fatalf("read-only write error = %v, want ErrUnsupported", err)
	}
	roLease.Release()
	roSession.Close()

	if err := provider.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := lease.Execute(context.Background(), name, "SHOW DATABASES"); !errors.Is(err, contract.ErrRevoked) {
		t.Fatalf("released session error = %v, want ErrRevoked", err)
	}
	recovered, err := OpenSession(ctx, p, password)
	if err != nil {
		t.Fatalf("explicit IoTDB recovery failed: %v", err)
	}
	recoveredLease, err := recovered.(*Session).ReserveQuery(187004)
	if err != nil {
		recovered.Close()
		t.Fatal(err)
	}
	if _, err := recoveredLease.Execute(ctx, name, "SHOW DATABASES"); err != nil {
		recoveredLease.Release()
		recovered.Close()
		t.Fatalf("recovered IoTDB query failed: %v", err)
	}
	recoveredLease.Release()
	recovered.Close()
}

// TestNativeIoTDBTLSRoundTrip exercises a real IoTDB Thrift SSL listener. The
// fixture enables client authentication and supplies CA/client PEM paths.
func TestNativeIoTDBTLSRoundTrip(t *testing.T) {
	if os.Getenv("NYADB_IOTDB_TLS_IT") != "1" {
		t.Skip("set NYADB_IOTDB_TLS_IT=1 with an IoTDB TLS fixture")
	}
	p, err := connections.Defaults(connections.IoTDB)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name = 187301, "IoTDB TLS integration"
	p.Host = getenv("NYADB_IOTDB_TLS_HOST", "127.0.0.1")
	p.Port = uint16(atoi(getenv("NYADB_IOTDB_TLS_PORT", "26667"), 26667))
	p.Username = getenv("NYADB_IOTDB_TLS_USER", "root")
	p.TLSMode = getenv("NYADB_IOTDB_TLS_MODE", "verify-full")
	p.IoTDBOptions.CAFile = os.Getenv("NYADB_IOTDB_TLS_CA")
	p.IoTDBOptions.ClientCertFile = os.Getenv("NYADB_IOTDB_TLS_CERT")
	p.IoTDBOptions.ClientKeyFile = os.Getenv("NYADB_IOTDB_TLS_KEY")
	p.IoTDBOptions.ServerName = getenv("NYADB_IOTDB_TLS_SERVER_NAME", "localhost")
	p, err = connections.NormalizeProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := OpenSession(ctx, p, getenv("NYADB_IOTDB_TLS_PASSWORD", "root"))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	provider := session.(*Session)
	lease, err := provider.ReserveQuery(187301)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if _, err := lease.Execute(ctx, "root", "SHOW CURRENT_USER"); err != nil {
		t.Fatalf("TLS SHOW CURRENT_USER: %v", err)
	}
	if os.Getenv("NYADB_IOTDB_TLS_REQUIRE_CLIENT_CERT") == "1" {
		bad := p
		bad.IoTDBOptions.ClientCertFile = ""
		bad.IoTDBOptions.ClientKeyFile = ""
		badCtx, badCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer badCancel()
		if rejected, e := OpenSession(badCtx, bad, getenv("NYADB_IOTDB_TLS_PASSWORD", "root")); e == nil {
			rejected.Close()
			t.Fatal("IoTDB TLS listener accepted a connection without the required client certificate")
		}
	}
}

func TestNativeIoTDBTableDialectRoundTrip(t *testing.T) {
	if os.Getenv("NYADB_IOTDB_IT") != "1" {
		t.Skip("set NYADB_IOTDB_IT=1 with an owned disposable IoTDB fixture")
	}
	p, err := connections.Defaults(connections.IoTDB)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.Username = 187101, "IoTDB table integration", getenv("NYADB_IOTDB_HOST", "127.0.0.1"), uint16(atoi(getenv("NYADB_IOTDB_PORT", "6667"), 6667)), getenv("NYADB_IOTDB_USER", "root")
	p.Database = ""
	p.IoTDBOptions.Dialect = "table"
	p.IoTDBOptions.TimeZone = "UTC"
	p.IoTDBOptions.ConnectRetryMax = 5
	p, err = connections.NormalizeProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	if p.IoTDBOptions.TimeZone != "UTC" || p.IoTDBOptions.ConnectRetryMax != 5 {
		t.Fatalf("IoTDB connection options were not normalized: %+v", p.IoTDBOptions)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	session, err := OpenSession(ctx, p, getenv("NYADB_IOTDB_PASSWORD", "root"))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	provider := session.(*Session)
	database := "nyadb_table_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	lease, err := provider.ReserveQuery(187101)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	exec := func(sql string) {
		t.Helper()
		if _, err := lease.Execute(ctx, database, sql); err != nil {
			t.Fatalf("IoTDB table %s: %v", sql, err)
		}
	}
	exec("CREATE DATABASE \"" + database + "\"")
	defer func() { _, _ = lease.Execute(context.Background(), database, "DROP DATABASE \""+database+"\"") }()
	exec("CREATE TABLE \"" + database + "\".\"events\" (time TIMESTAMP TIME, device STRING TAG, value INT64 FIELD)")
	exec("INSERT INTO \"" + database + "\".\"events\"(time,device,value) VALUES(1,'a',42),(2,'a',43)")
	if explain, err := lease.Execute(ctx, database, "EXPLAIN SELECT * FROM \""+database+"\".\"events\""); err != nil {
		t.Logf("IoTDB table EXPLAIN unsupported: %v", err)
	} else if len(explain.Sets) == 0 || len(explain.Sets[0].Rows) == 0 {
		t.Fatalf("IoTDB table EXPLAIN returned no plan: %+v", explain)
	} else {
		t.Logf("IoTDB table EXPLAIN result: sets=%d rows=%d", len(explain.Sets), func() int {
			if len(explain.Sets) == 0 {
				return 0
			}
			return len(explain.Sets[0].Rows)
		}())
	}
	namespaces, err := provider.Namespaces(ctx)
	if err != nil || !containsNamespace(namespaces, database) {
		t.Fatalf("table SHOW DATABASES did not expose %s: %v (%v)", database, err, namespaces)
	}
	objects, err := provider.Browse(ctx, provider.Namespace(database))
	if err != nil || len(objects) != 1 || objects[0].Name != "events" || objects[0].Ref.Kind != "table" {
		t.Fatalf("table browse mismatch: objects=%+v err=%v", objects, err)
	}
	structure, err := provider.TableMetadata(ctx, objects[0].Ref)
	if err != nil || len(structure.Columns) != 3 || structure.Columns[0].Name != "time" || structure.Columns[1].Name != "device" || structure.Columns[2].Name != "value" || structure.Columns[0].Extra != "TIME" || structure.Columns[1].Extra != "TAG" {
		t.Fatalf("table metadata mismatch: structure=%+v err=%v", structure, err)
	}
	page, err := provider.DataRuntime().AdvancedLoader(ctx, p.ID, database, "events", contract.DataOptions{Object: objects[0].Ref, Offset: 0, Limit: 10})
	if err != nil || page == nil || len(page.Rows) != 2 || page.Rows[0][2].Text != "42" {
		t.Fatalf("table data page mismatch: page=%+v err=%v", page, err)
	}
	runtime := provider.DataRuntime()
	if !provider.Capabilities().EditableTables || !runtime.Capabilities.EditableTables {
		t.Fatal("table IoTDB session did not advertise editable tables")
	}
	if !runtime.Capabilities.Explain {
		t.Fatal("IoTDB EXPLAIN capability was not published")
	}
	if !runtime.Capabilities.Count || runtime.CountObservation == nil || !runtime.NativeFieldMetadata {
		t.Fatal("table count capability was not published")
	}
	count, err := runtime.CountObservation(ctx, p.ID, database, "events")
	if err != nil || count == nil || count.Value != 2 {
		t.Fatalf("table count mismatch: count=%+v err=%v", count, err)
	}
	chunk, err := runtime.Chunk(ctx, p.ID, database, "events", "device", *page.RowRefs[0], 0, 1)
	if err != nil || chunk == nil || chunk.Text != "a" || chunk.TotalUnits != 1 || chunk.HasMore {
		t.Fatalf("table field chunk mismatch: chunk=%+v err=%v", chunk, err)
	}
	exec("CREATE TABLE \"" + database + "\".\"chunks\" (time TIMESTAMP TIME, device STRING TAG, note STRING FIELD)")
	exec("INSERT INTO \"" + database + "\".\"chunks\"(time,device,note) VALUES(1,'unicode','猫🙂')")
	chunkObjects, err := provider.Browse(ctx, provider.Namespace(database))
	if err != nil || len(chunkObjects) != 2 {
		t.Fatalf("chunk table browse mismatch: objects=%+v err=%v", chunkObjects, err)
	}
	var chunkObject contract.ObjectRef
	for _, object := range chunkObjects {
		if object.Name == "chunks" {
			chunkObject = object.Ref
		}
	}
	chunkPage, err := runtime.AdvancedLoader(ctx, p.ID, database, "chunks", contract.DataOptions{Object: chunkObject, Offset: 0, Limit: 2})
	if err != nil || chunkPage == nil || len(chunkPage.RowRefs) != 1 {
		t.Fatalf("unicode chunk page mismatch: page=%+v err=%v", chunkPage, err)
	}
	firstRune, err := runtime.Chunk(ctx, p.ID, database, "chunks", "note", *chunkPage.RowRefs[0], 0, 1)
	if err != nil || firstRune == nil || firstRune.Text != "猫" || firstRune.TotalUnits != 2 || !firstRune.HasMore || firstRune.NextOffset != 1 {
		t.Fatalf("unicode first chunk mismatch: chunk=%+v err=%v", firstRune, err)
	}
	lastRune, err := runtime.Chunk(ctx, p.ID, database, "chunks", "note", *chunkPage.RowRefs[0], 1, 1)
	if err != nil || lastRune == nil || lastRune.Text != "🙂" || lastRune.NextOffset != 2 || lastRune.HasMore {
		t.Fatalf("unicode second chunk mismatch: chunk=%+v err=%v", lastRune, err)
	}
	if !runtime.Capabilities.EditableTables || runtime.Saver == nil || page.Editable == nil || !*page.Editable || len(page.RowSnapshots) != 2 {
		t.Fatalf("table editing capability mismatch: caps=%+v editable=%v snapshots=%d", runtime.Capabilities, page.Editable, len(page.RowSnapshots))
	}
	original := page.RowSnapshots[0]
	updated, err := runtime.Saver(ctx, p.ID, database, "events", []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"value": {Kind: contract.Integer, Text: "99"}}}})
	if err != nil || updated.Applied != 1 || updated.Outcomes[0].Saved == nil {
		t.Fatalf("table update mismatch: result=%+v err=%v", updated, err)
	}
	if _, err = runtime.Saver(ctx, p.ID, database, "events", []contract.DataEdit{{Kind: "update", Original: original, Values: map[string]contract.DataValue{"value": {Kind: contract.Integer, Text: "100"}}}}); !errors.Is(err, contract.ErrDataConflict) {
		t.Fatalf("stale table update err=%v", err)
	}
	inserted, err := runtime.Saver(ctx, p.ID, database, "events", []contract.DataEdit{{Kind: "insert", Values: map[string]contract.DataValue{
		"time": {Kind: contract.DateTime, Text: "3"}, "device": {Kind: contract.Text, Text: "b"}, "value": {Kind: contract.Integer, Text: "7"},
	}}})
	if err != nil || inserted.Applied != 1 || inserted.Outcomes[0].Saved == nil {
		t.Fatalf("table insert mismatch: result=%+v err=%v", inserted, err)
	}
	deleted, err := runtime.Saver(ctx, p.ID, database, "events", []contract.DataEdit{{Kind: "delete", Original: inserted.Outcomes[0].Saved}})
	if err != nil || deleted.Applied != 1 {
		t.Fatalf("table delete mismatch: result=%+v err=%v", deleted, err)
	}
	if err := provider.DataRuntime().Exporter(ctx, p.ID, database, "events", contract.DataOptions{Object: objects[0].Ref}, []string{"value"}, func(values []contract.DataValue) error {
		for _, value := range values {
			if value.Text != "99" && value.Text != "43" {
				return fmt.Errorf("unexpected exported value %q", value.Text)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("table export failed: %v", err)
	}
}

// TestNativeIoTDBClusterRoundTrip exercises the client cluster constructor
// against a real endpoint. The fixture may expose one node, which still
// verifies node_urls selection and the cluster handshake path.
func TestNativeIoTDBClusterRoundTrip(t *testing.T) {
	if os.Getenv("NYADB_IOTDB_IT") != "1" {
		t.Skip("set NYADB_IOTDB_IT=1 with an owned disposable IoTDB fixture")
	}
	host := getenv("NYADB_IOTDB_HOST", "127.0.0.1")
	port := uint16(atoi(getenv("NYADB_IOTDB_PORT", "6667"), 6667))
	p, err := connections.Defaults(connections.IoTDB)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.Username = 187201, "IoTDB cluster integration", host, port, getenv("NYADB_IOTDB_USER", "root")
	p.IoTDBOptions.NodeURLs = []string{"127.0.0.1:1", net.JoinHostPort(host, strconv.Itoa(int(port)))}
	p.IoTDBOptions.EnableCompression = os.Getenv("NYADB_IOTDB_COMPRESSION_IT") == "1"
	p, err = connections.NormalizeProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	session, err := OpenSession(ctx, p, getenv("NYADB_IOTDB_PASSWORD", "root"))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	lease, err := session.(*Session).ReserveQuery(uint64(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if _, err := lease.Execute(ctx, "", "SHOW DATABASES"); err != nil {
		t.Fatalf("cluster handshake query failed: %v", err)
	}
	tableProfile := p
	tableProfile.ID++
	tableProfile.IoTDBOptions.Dialect = "table"
	tableSession, err := OpenSession(ctx, tableProfile, getenv("NYADB_IOTDB_PASSWORD", "root"))
	if err != nil {
		t.Fatal(err)
	}
	tableLease, err := tableSession.(*Session).ReserveQuery(uint64(tableProfile.ID))
	if err != nil {
		tableSession.Close()
		t.Fatal(err)
	}
	if _, err := tableLease.Execute(ctx, "", "SHOW DATABASES"); err != nil {
		tableLease.Release()
		tableSession.Close()
		t.Fatalf("cluster table handshake query failed: %v", err)
	}
	tableLease.Release()
	tableSession.Close()
}

// TestNativeIoTDBCompressionRoundTrip verifies the optional Thrift compression
// path against a server that explicitly enables dn_rpc_thrift_compression.
// IoTDB servers with the setting disabled reject the compressed handshake.
func TestNativeIoTDBCompressionRoundTrip(t *testing.T) {
	if os.Getenv("NYADB_IOTDB_COMPRESSION_IT") != "1" {
		t.Skip("set NYADB_IOTDB_COMPRESSION_IT=1 with an IoTDB fixture that enables RPC compression")
	}
	host := getenv("NYADB_IOTDB_HOST", "127.0.0.1")
	port := uint16(atoi(getenv("NYADB_IOTDB_PORT", "6667"), 6667))
	password := getenv("NYADB_IOTDB_PASSWORD", "root")
	p, err := connections.Defaults(connections.IoTDB)
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Name, p.Host, p.Port, p.Username = 187301, "IoTDB compression integration", host, port, getenv("NYADB_IOTDB_USER", "root")
	p.IoTDBOptions.NodeURLs = []string{net.JoinHostPort(host, strconv.Itoa(int(port)))}
	p.IoTDBOptions.EnableCompression = true
	p, err = connections.NormalizeProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	openAndQuery := func(profile connections.Profile) {
		t.Helper()
		session, openErr := OpenSession(ctx, profile, password)
		if openErr != nil {
			t.Fatal(openErr)
		}
		defer session.Close()
		lease, leaseErr := session.(*Session).ReserveQuery(uint64(profile.ID))
		if leaseErr != nil {
			t.Fatal(leaseErr)
		}
		defer lease.Release()
		if _, queryErr := lease.Execute(ctx, "", "SHOW DATABASES"); queryErr != nil {
			t.Fatalf("compressed handshake query failed: %v", queryErr)
		}
	}
	openAndQuery(p)
	table := p
	table.ID++
	table.IoTDBOptions.Dialect = "table"
	openAndQuery(table)
}

func containsNamespace(values []contract.Namespace, name string) bool {
	for _, value := range values {
		if value.Ref.Catalog == name || value.Label == name {
			return true
		}
	}
	return false
}

func getenv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func atoi(value string, fallback int) int {
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 || parsed > 65535 {
		return fallback
	}
	return parsed
}
