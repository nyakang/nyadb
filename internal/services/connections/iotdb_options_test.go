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

func TestIoTDBTLSURIAndValidation(t *testing.T) {
	parsed, err := ParseURI("iotdb://root@db.example:6667/root?tls_mode=verify-full&ca_file=%2Fetc%2Fiotdb%2Fca.pem&client_cert_file=%2Fetc%2Fiotdb%2Fclient.pem&client_key_file=%2Fetc%2Fiotdb%2Fclient.key&server_name=db.example")
	if err != nil {
		t.Fatal(err)
	}
	p := parsed.Profile
	if p.TLSMode != "verify-full" || p.IoTDBOptions.CAFile != "/etc/iotdb/ca.pem" || p.IoTDBOptions.ClientCertFile == "" || p.IoTDBOptions.ServerName != "db.example" {
		t.Fatalf("TLS URI options were not retained: %+v", p)
	}
	p.IoTDBOptions.InsecureSkipVerify = true
	if _, err := NormalizeProfile(p); err == nil {
		t.Fatal("verify-full must reject insecure certificate bypass")
	}
	if _, err := ParseURI("iotdb://root@db.example:6667/root?ssl=false&ca_file=%2Ftmp%2Fca.pem"); err == nil {
		t.Fatal("disabled TLS must reject certificate files")
	}
	if parsed, err := ParseURI("iotdb://root@db.example:6667/root?ssl=true"); err != nil || parsed.Profile.TLSMode != "require" {
		t.Fatalf("ssl=true must enable TLS require mode: %+v %v", parsed.Profile, err)
	}
	if parsed, err := ParseURI("iotdb://root@db.example:6667/ignored?db=root&nodes=db.example:6667&connect_timeout_ms=12000&ca_cert_path=%2Ftmp%2Fca&client_cert_path=%2Ftmp%2Fcrt&client_key_path=%2Ftmp%2Fkey&ssl=true"); err != nil || parsed.Profile.Database != "root" || parsed.Profile.IoTDBOptions.ConnectTimeoutSeconds != 12 || parsed.Profile.IoTDBOptions.CAFile != "/tmp/ca" {
		t.Fatalf("DBX IoTDB aliases were not retained: %+v %v", parsed.Profile, err)
	}
}
