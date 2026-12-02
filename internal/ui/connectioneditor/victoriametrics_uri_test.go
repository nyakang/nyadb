package connectioneditor

import (
	"github.com/nyakang/nyadb/internal/services/connections"
	"testing"
)

func TestVictoriaMetricsEditorHTTPImportPreservesLookbackAndSecretBoundary(t *testing.T) {
	s, _, _, _ := profileTestState(t)
	p, _ := connections.Defaults(connections.VictoriaMetrics)
	p.Name = "original"
	p.VictoriaMetricsOptions.Lookback = "7d"
	s.OpenProfile(p)
	s.BeginURIFromEditor()
	if err := s.ImportURI("https://fixture:temporary@vm.example.com/select/42:7/prometheus"); err != nil {
		t.Fatal(err)
	}
	got := s.Draft()
	if got.VictoriaMetricsOptions.Lookback != "7d" || got.VictoriaMetricsOptions.APIPath != "/select/42:7/prometheus" || got.TLSMode != "verify-full" || got.Username != "fixture" || s.connectionSecret != "temporary" || s.connectionSavePassword {
		t.Fatal("original window lost or credential persisted")
	}
	s.BeginURIFromEditor()
	if err := s.ImportURI("https://fixture:next@vm.example.com/select/43/prometheus?lookback=30m"); err != nil {
		t.Fatal(err)
	}
	if s.Draft().VictoriaMetricsOptions.Lookback != "30m" {
		t.Fatal("explicit imported window ignored")
	}
	s.BeginURIFromEditor()
	before := s.Draft()
	secret := s.connectionSecret
	if err := s.ImportURI("https://fixture:next@vm.example.com/select/43/prometheus?sslmode=disable"); err == nil || s.Draft().VictoriaMetricsOptions != before.VictoriaMetricsOptions || s.connectionSecret != secret {
		t.Fatal("invalid import changed draft")
	}
	s.Close()
	s.BeginURI("")
	if err := s.ImportURI("https://vm.example.com/prometheus"); err == nil {
		t.Fatal("unselected HTTP inferred database product")
	}
}
