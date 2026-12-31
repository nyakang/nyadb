package connectioneditor

import (
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestDremioModeKeepsCustomPortAndDropsIncompatiblePin(t *testing.T) {
	s := New(Dependencies{})
	defer s.Close()
	if err := s.OpenNew(connections.Dremio, ""); err != nil {
		t.Fatal(err)
	}
	a := &s.connectionDraft.DremioOptions
	legacy := connections.ManagedDriver{Key: "dremio", Version: "legacy-26.0.5", SHA256: strings.Repeat("a", 64), Directory: t.TempDir(), Profiles: []string{"dremio"}, JDBCClass: "com.dremio.jdbc.Driver"}
	s.selectDremioDriver(legacy)
	if a.DriverVersion != legacy.Version || s.connectionPort != "31010" {
		t.Fatal("legacy defaults")
	}
	picker := s.EngineFileVersion()
	s.switchDremioMode(true)
	if a.DriverVersion != "" || a.DriverSHA256 != "" || s.connectionPort != "32010" || picker == s.EngineFileVersion() {
		t.Fatal("stale driver or port")
	}
	s.selectDremioDriver(legacy)
	if a.DriverVersion != "" || s.driverWork.message == "" {
		t.Fatal("accepted wrong driver class")
	}
	flight := legacy
	flight.Version, flight.JDBCClass = "arrow-flight-sql-18.3.0", "org.apache.arrow.driver.jdbc.ArrowFlightJdbcDriver"
	s.selectDremioDriver(flight)
	s.BeginURIFromEditor()
	if err := s.ImportURI("jdbc:arrow-flight-sql://host:40000/?useEncryption=false"); err != nil || s.connectionDraft.DremioOptions.DriverVersion != flight.Version {
		t.Fatal("same mode", err)
	}
	s.switchDremioMode(false)
	if s.connectionPort != "40000" {
		t.Fatal("changed custom port")
	}
	s.selectDremioDriver(legacy)
	s.BeginURIFromEditor()
	if err := s.ImportURI("jdbc:arrow-flight-sql://host/?useEncryption=false"); err != nil || s.connectionDraft.DremioOptions.Mode != connections.DremioFlight || s.connectionDraft.DremioOptions.DriverVersion != "" {
		t.Fatal("different URI mode", err)
	}
}
