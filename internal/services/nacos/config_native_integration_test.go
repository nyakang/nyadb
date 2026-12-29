package nacos

import (
	"context"
	"fmt"
	"github.com/nyakang/nyadb/internal/services/connections"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestNativeNacosNamespaceAndConfigCRUDFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_IT") != "1" {
		t.Skip("requires explicit disposable Nacos server")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_PORT required")
	}
	p, _ := connections.Defaults(connections.Nacos)
	p.ID = 903
	p.Name = "Nacos fixture"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*Session)
	defer s.Close()
	id := fmt.Sprintf("nyadb_%d", time.Now().UnixNano())
	if err := s.CreateNamespace(ctx, id, "NyaDB test", "ephemeral"); err != nil {
		t.Fatal("create namespace: ", err)
	}
	defer s.DeleteNamespace(context.Background(), id)
	found, err := s.Namespaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	present := false
	for _, n := range found {
		if n.ID == id {
			present = true
		}
	}
	if !present {
		t.Fatal("created namespace missing")
	}
	if err := s.UpdateNamespace(ctx, id, "NyaDB test renamed", "updated"); err != nil {
		t.Fatal("update namespace: ", err)
	}
	updated := false
	for _, n := range mustNamespaces(t, s, ctx) {
		if n.ID == id && n.Name == "NyaDB test renamed" {
			updated = true
		}
	}
	if !updated {
		t.Fatal("updated namespace missing")
	}
	item := ConfigItem{DataID: "nyadb-test", Group: "DEFAULT_GROUP", Tenant: id, Content: "hello: world", Type: "yaml"}
	if err := s.PublishConfig(ctx, item); err != nil {
		t.Fatal("publish config: ", err)
	}
	defer s.DeleteConfig(context.Background(), id, item.DataID, item.Group)
	searchMatches, err := s.SearchConfigContent(ctx, id, "world", item.Group, 10)
	if err != nil || len(searchMatches) != 1 || searchMatches[0].DataID != item.DataID || searchMatches[0].Line != 1 {
		t.Fatalf("content search: %+v %v", searchMatches, err)
	}
	if _, err := s.SearchConfigContent(ctx, id, "missing-value", item.Group, 10); err != nil {
		t.Fatal("content search no-match: ", err)
	}
	dashboard, err := s.Dashboard(ctx, id)
	if err != nil || dashboard.Status != "UP" || dashboard.ConfigCount < 1 || dashboard.NamespaceCount < 1 {
		t.Fatalf("dashboard: %+v %v", dashboard, err)
	}
	username := fmt.Sprintf("nyadb-user-%d", time.Now().UnixNano())
	if err := s.CreateUser(ctx, username, "Secret123!"); err != nil {
		t.Fatal("create user: ", err)
	}
	defer s.DeleteUser(context.Background(), username)
	users, total, err := s.ListUsers(ctx, username, 1, 10)
	if err != nil || total < 1 || len(users) != 1 || users[0].Username != username {
		t.Fatalf("list users: total=%d users=%+v err=%v", total, users, err)
	}
	if err := s.UpdateUserPassword(ctx, username, "Secret456!"); err != nil {
		t.Fatal("update user password: ", err)
	}
	role := fmt.Sprintf("nyadb-role-%d", time.Now().UnixNano())
	if err := s.AssignRole(ctx, username, role); err != nil {
		t.Fatal("assign role: ", err)
	}
	roles, total, err := s.ListRoles(ctx, username, role, 1, 10)
	if err != nil || total < 1 || len(roles) != 1 || roles[0].Role != role {
		t.Fatalf("list roles: total=%d roles=%+v err=%v", total, roles, err)
	}
	resource := "nyadb:*:*"
	if err := s.GrantPermission(ctx, role, resource, "rw"); err != nil {
		t.Fatal("grant permission: ", err)
	}
	permissions, total, err := s.ListPermissions(ctx, role, resource, 1, 10)
	if err != nil || total < 1 || len(permissions) != 1 || permissions[0].Action != "rw" {
		t.Fatalf("list permissions: total=%d permissions=%+v err=%v", total, permissions, err)
	}
	if err := s.RevokePermission(ctx, role, resource, "rw"); err != nil {
		t.Fatal("revoke permission: ", err)
	}
	if err := s.RemoveRole(ctx, username, role); err != nil {
		t.Fatal("remove role: ", err)
	}
	if err := s.DeleteUser(ctx, username); err != nil {
		t.Fatal("delete user: ", err)
	}
	if listed, total, listErr := s.ListConfigs(ctx, id, item.DataID, 1, 10); listErr != nil || total < 1 || len(listed) < 1 {
		t.Fatalf("published config not listed: %d %+v %v", total, listed, listErr)
	}
	got, err := s.GetConfig(ctx, id, item.DataID, item.Group)
	if err != nil || got.Content != item.Content {
		t.Fatalf("get config: %+v %v", got, err)
	}
	history, err := s.ListConfigHistory(ctx, id, item.DataID, item.Group, 1, 20)
	if err != nil || len(history) == 0 || history[0].DataID != item.DataID {
		t.Fatalf("config history: %+v %v", history, err)
	}
	if _, err := s.GetConfigHistory(ctx, id, item.DataID, item.Group, history[0].ID); err != nil {
		t.Fatal("get config history: ", err)
	}
	list, total, err := s.ListConfigs(ctx, id, item.DataID, 1, 10)
	if err != nil || total < 1 || len(list) < 1 {
		t.Fatalf("list configs: %d %+v %v", total, list, err)
	}
	if err := s.DeleteConfig(ctx, id, item.DataID, item.Group); err != nil {
		t.Fatal("delete config: ", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := s.GetConfig(ctx, id, item.DataID, item.Group); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("deleted config still readable")
}

func mustNamespaces(t *testing.T, s *Session, ctx context.Context) []Namespace {
	t.Helper()
	items, err := s.Namespaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return items
}
