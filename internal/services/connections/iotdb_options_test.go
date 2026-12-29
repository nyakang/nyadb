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
