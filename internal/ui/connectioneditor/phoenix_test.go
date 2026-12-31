package connectioneditor

import (
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestPhoenixModeKeepsCustomPortAndDropsIncompatiblePin(t *testing.T) {
	s := New(Dependencies{})
	defer s.Close()
	if err := s.OpenNew(connections.Phoenix, ""); err != nil {
		t.Fatal(err)
	}
	a := &s.connectionDraft.PhoenixOptions
	direct := connections.ManagedDriver{Key: "phoenix", Version: "direct-5.2.1", SHA256: strings.Repeat("a", 64), Directory: t.TempDir(), Profiles: []string{"phoenix"}, JDBCClass: "org.apache.phoenix.jdbc.PhoenixDriver"}
	s.selectPhoenixDriver(direct)
	if a.DriverVersion != direct.Version || s.connectionPort != "2181" {
		t.Fatal("direct defaults")
	}
	picker := s.EngineFileVersion()
	s.switchPhoenixMode(true)
	if a.DriverVersion != "" || a.DriverSHA256 != "" || s.connectionPort != "8765" || picker == s.EngineFileVersion() {
		t.Fatal("stale driver or port")
	}
	s.selectPhoenixDriver(direct)
	if a.DriverVersion != "" || s.driverWork.message == "" {
		t.Fatal("accepted wrong driver class")
	}
	thin := direct
	thin.Version, thin.JDBCClass = "query-server-6.0.0", "org.apache.phoenix.queryserver.client.Driver"
	s.selectPhoenixDriver(thin)
	s.BeginURIFromEditor()
	if err := s.ImportURI("jdbc:phoenix:thin:url=http://host:40000;serialization=PROTOBUF"); err != nil || s.connectionDraft.PhoenixOptions.DriverVersion != thin.Version {
		t.Fatal("same mode", err)
	}
	s.switchPhoenixMode(false)
	if s.connectionPort != "40000" {
		t.Fatal("changed custom port")
	}
	s.selectPhoenixDriver(direct)
	s.BeginURIFromEditor()
	if err := s.ImportURI("jdbc:phoenix:thin:url=http://host:8765;serialization=PROTOBUF"); err != nil || s.connectionDraft.PhoenixOptions.Mode != connections.PhoenixQueryServer || s.connectionDraft.PhoenixOptions.DriverVersion != "" {
		t.Fatal("different URI mode", err)
	}
}
