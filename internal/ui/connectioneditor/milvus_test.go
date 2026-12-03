package connectioneditor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestMilvusEditorAuthClearsPrincipalAndRollsBackLockedVault(t *testing.T) {
	s, _, service, _ := profileTestState(t)
	p, _ := connections.Defaults(connections.Milvus)
	p.Name, p.Username, p.Database, p.MilvusOptions.Auth = "original", "original_user", "original_database", "password"
	p, err := service.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	vault := &memoryCredentialVault{secrets: map[string]string{fmt.Sprintf("%d/", p.ID): "original-token"}}
	s.SetCredentialVault(vault)
	s.OpenProfile(p)
	s.connectionDraft.Database = "replacement"
	s.connectionSecret, s.connectionSavePassword = "replacement-token", true
	vault.setErr = errors.New("locked")
	s.Save()
	got, err := service.Get(context.Background(), p.ID)
	if err != nil || got.Database != p.Database || s.Error() == "" || vault.secrets[fmt.Sprintf("%d/", p.ID)] != "original-token" {
		t.Fatal("vault failure did not roll back native profile")
	}
	vault.setErr, vault.getErr = nil, errors.New("locked read")
	s.OpenProfile(p)
	s.setMilvusAuth("none")
	s.Save()
	got, err = service.Get(context.Background(), p.ID)
	if err != nil || got.MilvusOptions.Auth != "password" || !strings.Contains(s.Error(), "解锁") {
		t.Fatal("locked auth transition changed profile")
	}
	vault.getErr = nil
	s.OpenProfile(p)
	s.setMilvusAuth("none")
	if s.connectionDraft.Username != "" || s.connectionDraft.Database != p.Database || s.connectionSecret != "" || s.connectionSavePassword {
		t.Fatal("anonymous selection did not clear principal while retaining database")
	}
	s.Save()
	got, err = service.Get(context.Background(), p.ID)
	if _, found, _ := vault.Get(p.ID, ""); found || err != nil || s.Error() != "" || got.MilvusOptions.Auth != "none" || got.Username != "" {
		t.Fatal("explicit anonymous save retained credential", s.Error())
	}
}
