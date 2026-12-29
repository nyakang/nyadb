package connections

import "testing"

func TestIoTDBOptionsNormalizeLegacyAndConnectionTuning(t *testing.T) {
	legacy, err := NormalizeIoTDBOptions(IoTDBOptions{Version: 1, Dialect: "tree", ConnectTimeoutSeconds: 10, QueryTimeoutSeconds: 60, FetchSize: 1024, MaxConnections: 4, SQLMaxConnections: 4})
	if err != nil {
		t.Fatal(err)
	}
	if legacy.TimeZone != "Asia/Shanghai" || legacy.ConnectRetryMax != 3 {
		t.Fatalf("legacy defaults were not restored: %+v", legacy)
	}
	parsed, err := ParseURI("iotdb://root@localhost:6667/root?time_zone=UTC&connect_retry_max=5")
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Profile.IoTDBOptions.TimeZone != "UTC" || parsed.Profile.IoTDBOptions.ConnectRetryMax != 5 {
		t.Fatalf("URI tuning was not retained: %+v", parsed.Profile.IoTDBOptions)
	}
}

func TestIoTDBOptionsClusterAndCompressionURI(t *testing.T) {
	parsed, err := ParseURI("iotdb://root@localhost:6667/root?sql_dialect=table&node_urls=127.0.0.1:6667,127.0.0.1:6668&enable_compression=true&rpc_compression=false")
	if err != nil {
		t.Fatal(err)
	}
	o := parsed.Profile.IoTDBOptions
	if !o.EnableCompression || len(o.NodeURLs) != 2 || o.NodeURLs[0] != "127.0.0.1:6667" || o.NodeURLs[1] != "127.0.0.1:6668" {
		t.Fatalf("cluster options were not retained: %+v", o)
	}
	if _, err := ParseURI("iotdb://root@localhost:6667/root?node_urls=not-an-endpoint"); err == nil {
		t.Fatal("invalid node URL was accepted")
	}
	o.NodeURLs = append(o.NodeURLs, " ")
	if _, err := NormalizeIoTDBOptions(o); err == nil {
		t.Fatal("empty node URL was silently discarded")
	}
}
