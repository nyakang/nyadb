package connectioneditor

import (
	"context"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestIoTDBEditorURIVaultAndAdvancedOptions(t *testing.T) {
	s, _, service, _ := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	if err := s.ImportURI("iotdb://root:original%3Asecret@localhost:6667/root.metrics?sql_dialect=table&query_timeout=120&fetch_size=2048&max_connections=7&sql_max_connections=3&connect_retry_max=5&time_zone=UTC&read_only=true"); err != nil {
		t.Fatal(err)
	}
	if s.connectionSecret != "original:secret" || s.connectionDraft.Kind != connections.IoTDB {
		t.Fatalf("URI did not preserve IoTDB profile and secret: kind=%s secret=%q", s.connectionDraft.Kind, s.connectionSecret)
	}
	if s.connectionDraft.IoTDBOptions.Dialect != "table" || s.connectionDraft.IoTDBOptions.QueryTimeoutSeconds != 120 || s.connectionDraft.IoTDBOptions.FetchSize != 2048 || s.connectionDraft.IoTDBOptions.ConnectRetryMax != 5 || s.connectionDraft.IoTDBOptions.TimeZone != "UTC" || !s.connectionDraft.IoTDBOptions.ReadOnly {
		t.Fatalf("IoTDB URI options were not applied: %+v", s.connectionDraft.IoTDBOptions)
	}
	s.Save()
	profiles, err := service.List(context.Background())
	if err != nil || len(profiles) != 1 || s.Error() != "" {
		t.Fatalf("IoTDB editor save failed: %v %s", err, s.Error())
	}
	if profiles[0].Kind != connections.IoTDB || profiles[0].IoTDBOptions.SQLMaxConnections != 3 {
		t.Fatalf("saved IoTDB options changed: %+v", profiles[0])
	}
}
