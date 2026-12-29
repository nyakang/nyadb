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

func TestIoTDBEditorTLSFilePickerPreservesFreshSelectionAndRejectsStaleOrDisabled(t *testing.T) {
	s, _, _, _ := profileTestState(t)
	if err := s.OpenNew(connections.IoTDB, ""); err != nil {
		t.Fatal(err)
	}
	s.connectionDraft.TLSMode = "verify-full"
	s.SetEngineFilePicker(func(EngineFile, int, uint64) {})
	s.SelectEngineFile(IoTDBCAFile, -1, s.EngineFileVersion(), "/owned/ca.crt")
	s.SelectEngineFile(IoTDBCertificateFile, -1, s.EngineFileVersion(), "/owned/client.crt")
	s.SelectEngineFile(IoTDBKeyFile, -1, s.EngineFileVersion(), "/owned/client.key")
	if got := s.connectionDraft.IoTDBOptions; got.CAFile != "/owned/ca.crt" || got.ClientCertFile != "/owned/client.crt" || got.ClientKeyFile != "/owned/client.key" {
		t.Fatalf("IoTDB TLS picker did not update all paths: %+v", got)
	}
	oldVersion := s.EngineFileVersion()
	s.SelectEngineFile(IoTDBCAFile, -1, oldVersion-1, "/late/ca.crt")
	if s.connectionDraft.IoTDBOptions.CAFile != "/owned/ca.crt" {
		t.Fatal("stale IoTDB TLS picker completion was accepted")
	}
	s.connectionDraft.TLSMode = "disable"
	s.SelectEngineFile(IoTDBCAFile, -1, s.EngineFileVersion(), "/disabled/ca.crt")
	if s.connectionDraft.IoTDBOptions.CAFile != "/owned/ca.crt" {
		t.Fatal("disabled IoTDB TLS picker completion was accepted")
	}
}
