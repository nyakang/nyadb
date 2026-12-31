package connectioneditor

import (
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestKylinDraftKeepsPinAndProjectSeparate(t *testing.T) {
	s := New(Dependencies{})
	defer s.Close()
	if err := s.OpenNew(connections.Kylin, ""); err != nil {
		t.Fatal(err)
	}
	if s.connectionPort != "7070" || s.connectionDraft.Username != "ADMIN" {
		t.Fatal("catalog defaults")
	}
	d := connections.ManagedDriver{Key: "kylin", Version: "5.0.5", SHA256: strings.Repeat("e", 64), Profiles: []string{"kylin"}, Directory: t.TempDir()}
	s.selectKylinDriver(d)
	s.BeginURIFromEditor()
	if err := s.ImportURI("jdbc:kylin://user:a%40b@host:7700/MixedCase"); err != nil {
		t.Fatal(err)
	}
	p := s.connectionDraft
	if p.KylinOptions.DriverSHA256 != d.SHA256 || p.Database != "MixedCase" || s.connectionPort != "7700" || s.connectionSecret != "a@b" {
		t.Fatal("import discarded target or pin")
	}
	d.Key = "iris"
	d.Version = "other"
	s.selectKylinDriver(d)
	if s.driverWork.message == "" || s.connectionDraft.KylinOptions.DriverVersion != "5.0.5" {
		t.Fatal("foreign package replaced pin")
	}
	s.kylinNumbers[1] = "3601"
	if _, err := s.validateKylinDraft(p); err == nil {
		t.Fatal("invalid timeout")
	}
}
