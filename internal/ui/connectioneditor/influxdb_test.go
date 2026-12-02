package connectioneditor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestInfluxDBEditorModeTransitionsPreserveTransportAndSeparateScope(t *testing.T) {
	s := New(Dependencies{})
	if err := s.OpenNew(connections.InfluxDB, ""); err != nil {
		t.Fatal(err)
	}
	s.connectionDraft.Name = "original"
	s.connectionDraft.Database = "original-db"
	s.connectionDraft.InfluxDBOptions.APIPath = "/proxy"
	s.engineNumbers = [4]string{"11", "42"}
	s.setInfluxDBAuth("basic")
	s.connectionDraft.Username, s.connectionSecret, s.connectionSavePassword = "original-user", "original-password", true
	s.setInfluxDBVersion(2)
	o := s.connectionDraft.InfluxDBOptions
	if o.ServerVersion != 2 || o.Language != "flux" || o.Auth != "token" || o.APIPath != "/proxy" || s.connectionDraft.Database != "" || s.connectionDraft.Username != "" || s.connectionSecret != "" || s.connectionSavePassword || s.engineNumbers[1] != "42" {
		t.Fatal("version transition reused incompatible scope/credential or lost transport")
	}
	if _, err := s.draftProfile(); err == nil {
		t.Fatal("V2 missing organization accepted")
	}
	s.connectionDraft.InfluxDBOptions.Organization = "original org"
	s.connectionDraft.Database, s.connectionSecret, s.connectionSavePassword = "original-bucket", "original-token", true
	s.setInfluxDBLanguage("influxql")
	if s.connectionDraft.Database != "" || s.connectionSecret != "original-token" || !s.connectionSavePassword || s.connectionDraft.InfluxDBOptions.Organization != "original org" {
		t.Fatal("language change reused bucket or repurposed credential")
	}
	s.connectionDraft.Database = "explicit-mapping"
	p, err := s.draftProfile()
	if err != nil || p.InfluxDBOptions.Language != "influxql" || p.InfluxDBOptions.RequestTimeoutSeconds != 42 {
		t.Fatal("explicit mapping rejected", err)
	}
	s.setInfluxDBVersion(1)
	if s.connectionDraft.InfluxDBOptions != (connections.InfluxDBOptions{Version: 1, ServerVersion: 1, Language: "influxql", Auth: "none", APIPath: "/proxy", ConnectTimeoutSeconds: 10, RequestTimeoutSeconds: 40}) || s.connectionDraft.Database != "" || s.connectionSecret != "" || s.connectionSavePassword {
		t.Fatal("V1 retained V2 identity")
	}
	s.setInfluxDBLanguage("flux")
	s.setInfluxDBVersion(3)
	s.setInfluxDBAuth("token")
	if s.connectionDraft.InfluxDBOptions.ServerVersion != 1 || s.connectionDraft.InfluxDBOptions.Language != "influxql" || s.connectionDraft.InfluxDBOptions.Auth != "none" {
		t.Fatal("incompatible mode transition accepted")
	}
	s.engineNumbers[0] = "invalid"
	if _, err = s.draftProfile(); err == nil {
		t.Fatal("invalid raw timeout ignored")
	}
}

func TestInfluxDBEditorVaultRollbackUnlockAndURIReplacement(t *testing.T) {
	s, _, service, _ := profileTestState(t)
	parsed, err := connections.ParseURI("influxdb://original-user:original-password@localhost?db=original")
	if err != nil {
		t.Fatal(err)
	}
	p, err := service.Create(context.Background(), parsed.Profile)
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("%d/", p.ID)
	vault := &memoryCredentialVault{secrets: map[string]string{key: parsed.Password}}
	s.SetCredentialVault(vault)
	s.OpenProfile(p)
	s.setInfluxDBVersion(2)
	s.connectionDraft.InfluxDBOptions.Organization = "original org"
	s.connectionSecret, s.connectionSavePassword = "replacement-token", true
	vault.setErr = errors.New("locked write")
	s.Save()
	got, err := service.Get(context.Background(), p.ID)
	if err != nil || got.InfluxDBOptions != p.InfluxDBOptions || got.Username != p.Username || got.Database != p.Database || vault.secrets[key] != parsed.Password || s.Error() == "" {
		t.Fatal("failed credential save changed original profile", err)
	}
	vault.setErr, vault.getErr = nil, errors.New("locked read")
	s.OpenProfile(p)
	s.BeginURIFromEditor()
	if err = s.ImportURI("influxdb://localhost?version=2&org=original&token=replacement-token"); err != nil {
		t.Fatal(err)
	}
	if !s.connectionPasswordLoadFailed || s.connectionSecret != "replacement-token" {
		t.Fatal("URI replacement lost vault failure or temporary credential")
	}
	s.Save()
	got, err = service.Get(context.Background(), p.ID)
	if err != nil || got.InfluxDBOptions != p.InfluxDBOptions || !strings.Contains(s.Error(), "解锁") || vault.secrets[key] != parsed.Password {
		t.Fatal("locked URI transition repurposed credential", err)
	}
	vault.getErr = nil
	s.OpenProfile(p)
	s.BeginURIFromEditor()
	if err = s.ImportURI("influxdb://localhost?db=original"); err != nil {
		t.Fatal(err)
	}
	if s.connectionSecret != "" || s.connectionSavePassword || !s.currentCredentialWasSaved() || vault.secrets[key] != parsed.Password {
		t.Fatal("URI import changed saved secret or lost original credential ownership")
	}
	s.Close()
	if vault.secrets[key] != parsed.Password {
		t.Fatal("cancelled import erased saved credential")
	}
	s.OpenProfile(p)
	s.setInfluxDBAuth("none")
	s.Save()
	got, err = service.Get(context.Background(), p.ID)
	if _, found := vault.secrets[key]; found || err != nil || got.InfluxDBOptions.Auth != "none" || got.Username != "" || s.Error() != "" {
		t.Fatal("explicit anonymous save retained incompatible credential", s.Error(), err)
	}
}

func TestInfluxDBEditorSavesExplicitEmptyBasicPassword(t *testing.T) {
	s, _, service, _ := profileTestState(t)
	vault := &memoryCredentialVault{secrets: map[string]string{}}
	s.SetCredentialVault(vault)
	if err := s.ImportURI("influxdb://original-user:@localhost?db=original"); err != nil {
		t.Fatal(err)
	}
	s.connectionSavePassword = true
	s.Save()
	profiles, err := service.List(context.Background())
	if err != nil || len(profiles) != 1 || s.Error() != "" {
		t.Fatal("empty basic password save", s.Error(), err)
	}
	p := profiles[0]
	secret, found, err := vault.Get(p.ID, "")
	if err != nil || !found || secret != "" {
		t.Fatal("explicit empty basic password was discarded", err)
	}
	s.OpenProfile(p)
	if !s.connectionSavePassword || s.connectionSecret != "" {
		t.Fatal("reopen lost explicit empty password")
	}
}
