package nacos

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/nyakang/nyadb/internal/services/connections"
)

func TestNacosV3AccessControlFallbackUsesV3PathsAndHeader(t *testing.T) {
	var mu sync.Mutex
	var v3Requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/nacos/v3/") {
			if r.URL.Path != "/nacos/v3/auth/user/login" {
				if got := r.Header.Get("accessToken"); got != "v3-token" {
					t.Errorf("v3 %s accessToken header = %q", r.URL.Path, got)
				}
			}
			mu.Lock()
			v3Requests = append(v3Requests, r.URL.Path)
			mu.Unlock()
		}
		switch r.URL.Path {
		case "/nacos/v1/auth/login":
			w.WriteHeader(http.StatusGone)
		case "/nacos/v3/auth/user/login":
			fmt.Fprint(w, `{"code":0,"data":{"accessToken":"v3-token","tokenTtl":1800}}`)
		case "/nacos/v1/ns/operator/metrics":
			fmt.Fprint(w, `{"status":"UP"}`)
		case "/nacos/v1/auth/users", "/nacos/v1/auth/roles", "/nacos/v1/auth/permissions":
			w.WriteHeader(http.StatusGone)
		case "/nacos/v3/auth/user/list":
			fmt.Fprint(w, `{"code":0,"data":{"totalCount":1,"pageItems":[{"username":"alice"}]}}`)
		case "/nacos/v3/auth/role/list":
			fmt.Fprint(w, `{"code":0,"data":{"totalCount":1,"pageItems":[{"username":"alice","role":"reader"}]}}`)
		case "/nacos/v3/auth/permission/list":
			fmt.Fprint(w, `{"code":0,"data":{"totalCount":1,"pageItems":[{"role":"reader","resource":"*:*:*","action":"r"}]}}`)
		case "/nacos/v3/auth/user":
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected Nacos request %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	p, _ := connections.Defaults(connections.Nacos)
	p.ID, p.Name, p.Host, p.Port = 1, "nacos v3 test", u.Hostname(), uint16(port)
	p.Username = "alice"

	raw, err := OpenSession(context.Background(), p, "secret")
	if err != nil {
		t.Fatalf("profile=%+v err=%v", p, err)
	}
	s := raw.(*Session)
	defer s.Close()
	users, total, err := s.ListUsers(context.Background(), "alice", 1, 20)
	if err != nil || total != 1 || len(users) != 1 || users[0].Username != "alice" {
		t.Fatalf("users = %+v total=%d err=%v", users, total, err)
	}
	roles, total, err := s.ListRoles(context.Background(), "alice", "", 1, 20)
	if err != nil || total != 1 || len(roles) != 1 || roles[0].Role != "reader" {
		t.Fatalf("roles = %+v total=%d err=%v", roles, total, err)
	}
	permissions, total, err := s.ListPermissions(context.Background(), "reader", "", 1, 20)
	if err != nil || total != 1 || len(permissions) != 1 || permissions[0].Action != "r" {
		t.Fatalf("permissions = %+v total=%d err=%v", permissions, total, err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/nacos/v3/auth/user/list", "/nacos/v3/auth/role/list", "/nacos/v3/auth/permission/list"} {
		found := false
		for _, got := range v3Requests {
			if got == path {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing v3 request %s in %v", path, v3Requests)
		}
	}
}
