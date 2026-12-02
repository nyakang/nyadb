package connectioneditor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestVictoriaMetricsEditorAuthAndVaultRollback(t *testing.T) {
	s, _, service, _ := profileTestState(t)
	p, _ := connections.Defaults(connections.VictoriaMetrics)
	p.Username = "fixture"
	p.Name, p.VictoriaMetricsOptions.Auth = "original", "basic"
	p, err := service.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	vault := &memoryCredentialVault{secrets: map[string]string{fmt.Sprintf("%d/", p.ID): "original-token"}}
	s.SetCredentialVault(vault)
	s.OpenProfile(p)
	s.connectionDraft.Host = "replacement"
	s.connectionSecret, s.connectionSavePassword = "replacement-token", true
	vault.setErr = errors.New("locked")
	s.Save()
	got, err := service.Get(context.Background(), p.ID)
	if err != nil || got.Host != p.Host || s.Error() == "" || vault.secrets[fmt.Sprintf("%d/", p.ID)] != "original-token" {
		t.Fatal("vault failure did not roll back native profile")
	}
	vault.setErr, vault.getErr = nil, errors.New("locked read")
	s.OpenProfile(p)
	s.setVictoriaMetricsAuth("none")
	s.Save()
	got, err = service.Get(context.Background(), p.ID)
	if err != nil || got.VictoriaMetricsOptions.Auth != "basic" || !strings.Contains(s.Error(), "解锁") {
		t.Fatal("locked auth transition changed profile")
	}
	vault.getErr = nil
	s.OpenProfile(p)
	s.setVictoriaMetricsAuth("none")
	if s.connectionDraft.Username != "" || s.connectionDraft.Database != p.Database || s.connectionSecret != "" || s.connectionSavePassword {
		t.Fatal("authentication change altered native scope")
	}
	s.Save()
	got, err = service.Get(context.Background(), p.ID)
	if _, found, _ := vault.Get(p.ID, ""); found || err != nil || s.Error() != "" || got.VictoriaMetricsOptions.Auth != "none" {
		t.Fatal("explicit anonymous save retained credential", s.Error())
	}
}
