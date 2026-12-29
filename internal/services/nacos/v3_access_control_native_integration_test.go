package nacos

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestNativeNacosV3AccessControlLifecycleFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_V3_ACL_IT") != "1" {
		t.Skip("requires explicit authenticated Nacos 3 fixture")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_V3_ACL_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_V3_ACL_PORT required")
	}
	adminUser, adminPassword := os.Getenv("NYADB_NACOS_V3_ACL_USERNAME"), os.Getenv("NYADB_NACOS_V3_ACL_PASSWORD")
	if adminUser == "" || adminPassword == "" {
		t.Fatal("NYADB_NACOS_V3_ACL_USERNAME and NYADB_NACOS_V3_ACL_PASSWORD required")
	}
	p, _ := connections.Defaults(connections.Nacos)
	p.ID, p.Name, p.Host, p.Port, p.Username = 909, "Nacos v3 ACL fixture", "127.0.0.1", uint16(port), adminUser
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	raw, err := OpenSession(ctx, p, adminPassword)
	if err != nil {
		t.Fatal("open Nacos v3 session: ", err)
	}
	s := raw.(*Session)
	defer s.Close()
	username := fmt.Sprintf("nyadb-v3-user-%d", time.Now().UnixNano())
	role := fmt.Sprintf("nyadb-v3-role-%d", time.Now().UnixNano())
	resource := fmt.Sprintf("nyadb-v3:%d:*", time.Now().UnixNano())
	if err := s.CreateUser(ctx, username, "Secret123!"); err != nil {
		t.Fatal("create user: ", err)
	}
	defer s.DeleteUser(context.Background(), username)
	users, total, err := s.ListUsers(ctx, username, 1, 20)
	if err != nil || total < 1 || len(users) != 1 || users[0].Username != username {
		t.Fatalf("list users: total=%d users=%+v err=%v", total, users, err)
	}
	if err := s.UpdateUserPassword(ctx, username, "Secret456!"); err != nil {
		t.Fatal("update user password: ", err)
	}
	if err := s.AssignRole(ctx, username, role); err != nil {
		t.Fatal("assign role: ", err)
	}
	roles, total, err := s.ListRoles(ctx, username, role, 1, 20)
	if err != nil || total < 1 || len(roles) != 1 || roles[0].Username != username || roles[0].Role != role {
		t.Fatalf("list roles: total=%d roles=%+v err=%v", total, roles, err)
	}
	if err := s.GrantPermission(ctx, role, resource, "rw"); err != nil {
		t.Fatal("grant permission: ", err)
	}
	permissions, total, err := s.ListPermissions(ctx, role, resource, 1, 20)
	if err != nil || total < 1 || len(permissions) != 1 || permissions[0].Role != role || permissions[0].Action != "rw" {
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
}
