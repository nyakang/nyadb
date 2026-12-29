// Package nacos implements the connection-only Nacos surface declared by DBX.
// The provider performs a real Nacos health request and optional username/password
// login. Namespace and configuration workspaces remain separate follow-up work.
package nacos

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
)

var (
	ErrInvalid  = errors.New("invalid Nacos connection")
	ErrProtocol = errors.New("invalid Nacos response")
)

type Session struct {
	mu       sync.Mutex
	id       int64
	client   *http.Client
	base     string
	username string
	password string
	token    string
	closed   bool
}

func OpenSession(ctx context.Context, p connections.Profile, password string) (contract.Session, error) {
	if ctx == nil {
		return nil, connections.ErrInvalid
	}
	p, err := connections.NormalizeProfile(p)
	if err != nil || p.Kind != connections.Nacos || p.ID <= 0 {
		return nil, connections.ErrInvalid
	}
	o := p.NacosOptions
	scheme := "http"
	if p.TLSMode != "disable" {
		scheme = "https"
	}
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: time.Duration(o.ConnectTimeoutSeconds) * time.Second}).DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: p.Host, InsecureSkipVerify: p.TLSMode == "require" || o.TLSSkipVerify}} // #nosec G402 -- explicit user setting.
	root := scheme + "://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))) + o.ContextPath
	s := &Session{id: p.ID, client: &http.Client{Transport: transport, Timeout: time.Duration(o.RequestTimeoutSeconds) * time.Second}, base: strings.TrimRight(root, "/"), username: p.Username, password: password}
	// Nacos keeps the health and several catalog endpoints public even when
	// authentication is enabled. A successful anonymous health check therefore
	// does not establish the credentials configured on the profile. Always run
	// the login handshake for an authenticated profile before accepting the
	// session, then verify health with the resulting token.
	if p.Username != "" {
		token, loginErr := s.login(ctx, p.Username, password)
		if loginErr != nil {
			_ = s.Close()
			return nil, safeError(loginErr)
		}
		s.token = token
	}
	if err := s.health(ctx, s.token); err != nil {
		_ = s.Close()
		return nil, safeError(err)
	}
	return s, nil
}

func (s *Session) health(ctx context.Context, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/v1/ns/operator/metrics", nil)
	if err != nil {
		return err
	}
	if token != "" {
		q := req.URL.Query()
		q.Set("accessToken", token)
		req.URL.RawQuery = q.Encode()
		// Nacos 3 Admin APIs read the token from a header, while Nacos 2
		// console APIs accept the query parameter. Sending both keeps the
		// provider compatible across the two API generations.
		req.Header.Set("accessToken", token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Nacos health returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *Session) login(ctx context.Context, user, password string) (string, error) {
	body := strings.NewReader(url.Values{"username": {user}, "password": {password}}.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/v1/auth/login", body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusInternalServerError {
			return s.loginV3(ctx, user, password)
		}
		return "", fmt.Errorf("Nacos login returned HTTP %d", resp.StatusCode)
	}
	return parseLoginToken(raw)
}

func (s *Session) loginV3(ctx context.Context, user, password string) (string, error) {
	body := strings.NewReader(url.Values{"username": {user}, "password": {password}}.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+"/v3/auth/user/login", body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("Nacos v3 login returned HTTP %d", resp.StatusCode)
	}
	return parseLoginToken(raw)
}

func parseLoginToken(raw []byte) (string, error) {
	var out struct {
		AccessToken string `json:"accessToken"`
		Data        *struct {
			AccessToken string `json:"accessToken"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return "", ErrProtocol
	}
	if out.AccessToken == "" && out.Data != nil {
		out.AccessToken = out.Data.AccessToken
	}
	if out.AccessToken == "" {
		return "", ErrProtocol
	}
	return out.AccessToken, nil
}

func (s *Session) ProfileID() int64                    { return s.id }
func (s *Session) Generation() uint64                  { return 1 }
func (s *Session) Capabilities() contract.Capabilities { return contract.Capabilities{} }
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.token = ""
	s.password = ""
	s.mu.Unlock()
	if t, ok := s.client.Transport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
	return nil
}
func safeError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if strings.Contains(err.Error(), "HTTP") {
		return err
	}
	return errors.New("Nacos connection failed")
}

var _ contract.Session = (*Session)(nil)

// Namespace is the stable Nacos namespace identity returned by the console API.
type Namespace struct {
	ID          string `json:"namespace"`
	Name        string `json:"namespaceShowName"`
	Description string `json:"namespaceDesc"`
}

type ConfigItem struct {
	DataID    string `json:"dataId"`
	Group     string `json:"group"`
	Tenant    string `json:"tenant"`
	Content   string `json:"content,omitempty"`
	Type      string `json:"type,omitempty"`
	Md5       string `json:"md5,omitempty"`
	Encrypted bool   `json:"encrypted,omitempty"`
}

type ConfigHistory struct {
	ID               string `json:"id"`
	DataID           string `json:"dataId"`
	Group            string `json:"group"`
	Tenant           string `json:"tenant,omitempty"`
	Type             string `json:"type,omitempty"`
	LastModified     int64  `json:"lastModified,omitempty"`
	Content          string `json:"content,omitempty"`
	EncryptedDataKey string `json:"encryptedDataKey,omitempty"`
}

// ConfigContentMatch identifies a real configuration whose stored content
// contains the requested literal. Line and snippet are calculated from the
// server response, so callers never search stale UI text.
type ConfigContentMatch struct {
	DataID  string
	Group   string
	Tenant  string
	Line    int
	Snippet string
}

type DashboardSnapshot struct {
	Status         string
	NamespaceCount int
	ConfigCount    int
	ServiceCount   int
}

type UserInfo struct {
	Username string `json:"username"`
}
type RoleBinding struct {
	Role     string `json:"role"`
	Username string `json:"username"`
}
type Permission struct {
	Role     string `json:"role"`
	Resource string `json:"resource"`
	Action   string `json:"action"`
}

type ServiceInfo struct {
	Name             string            `json:"name"`
	GroupName        string            `json:"groupName"`
	Clusters         string            `json:"clusters"`
	Healthy          bool              `json:"healthy"`
	ProtectThreshold float64           `json:"protectThreshold,omitempty"`
	Metadata         map[string]string `json:"metadata,omitempty"`
}

type ServiceCluster struct {
	Name          string            `json:"name"`
	Metadata      map[string]string `json:"metadata,omitempty"`
	HealthChecker map[string]any    `json:"healthChecker,omitempty"`
}

type ServiceDetails struct {
	Name             string            `json:"name"`
	GroupName        string            `json:"groupName"`
	NamespaceID      string            `json:"namespaceId"`
	ProtectThreshold float64           `json:"protectThreshold"`
	Metadata         map[string]string `json:"metadata,omitempty"`
	Clusters         []ServiceCluster  `json:"clusters,omitempty"`
	Hosts            []InstanceInfo    `json:"hosts,omitempty"`
}

type InstanceInfo struct {
	IP          string            `json:"ip"`
	Port        uint64            `json:"port"`
	Weight      float64           `json:"weight"`
	Healthy     bool              `json:"healthy"`
	Enabled     bool              `json:"enabled"`
	ServiceName string            `json:"serviceName"`
	ClusterName string            `json:"clusterName"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

func (s *Session) endpoint(ctx context.Context, method, path string, form url.Values) ([]byte, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, body)
	if err != nil {
		return nil, err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	s.mu.Lock()
	token, closed := s.token, s.closed
	s.mu.Unlock()
	if closed {
		return nil, contract.ErrRevoked
	}
	if token != "" {
		q := req.URL.Query()
		// Nacos 3 accepts the token in the standard Authorization header. Keep
		// the query form as well because several console APIs still resolve
		// accessToken from request parameters, including password updates.
		q.Set("accessToken", token)
		req.URL.RawQuery = q.Encode()
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("accessToken", token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Nacos API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

// endpointWithoutAuth is used only for Nacos operations that explicitly
// authenticate from username/password form fields. Nacos 3's password update
// endpoint rejects a bearer-authenticated request for another user before it
// evaluates those fields.
func (s *Session) endpointWithoutAuth(ctx context.Context, method, path string, form url.Values) ([]byte, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, body)
	if err != nil {
		return nil, err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, contract.ErrRevoked
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Nacos API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

func (s *Session) endpointV1V3(ctx context.Context, method, v1Path, v3Path string, form url.Values) ([]byte, error) {
	raw, err := s.endpoint(ctx, method, v1Path, form)
	if err != nil && isNacosCompatibilityFailure(err) {
		return s.endpoint(ctx, method, v3Path, form)
	}
	return raw, err
}

func isNacosCompatibilityFailure(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "HTTP 404") || strings.Contains(err.Error(), "HTTP 405") || strings.Contains(err.Error(), "HTTP 410") || strings.Contains(err.Error(), "HTTP 500") || strings.Contains(err.Error(), "HTTP 501")
}

func (s *Session) endpointListV1V3(ctx context.Context, v1Path, v3Path string, query url.Values) ([]byte, error) {
	path := v1Path
	if query != nil {
		path += "?" + query.Encode()
	}
	raw, err := s.endpoint(ctx, http.MethodGet, path, nil)
	if err == nil || !isNacosCompatibilityFailure(err) {
		return raw, err
	}
	path = v3Path
	if query != nil {
		path += "?" + query.Encode()
	}
	return s.endpoint(ctx, http.MethodGet, path, nil)
}

type nacosPagedResponse struct {
	Code int `json:"code"`
	Data *struct {
		Total int               `json:"totalCount"`
		Items []json.RawMessage `json:"pageItems"`
		List  []json.RawMessage `json:"list"`
	} `json:"data"`
	Total int               `json:"totalCount"`
	Items []json.RawMessage `json:"pageItems"`
}

func parseNacosPaged(raw []byte) (int, []json.RawMessage, error) {
	var envelope nacosPagedResponse
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return 0, nil, ErrProtocol
	}
	if envelope.Data != nil {
		items := envelope.Data.Items
		if len(items) == 0 {
			items = envelope.Data.List
		}
		total := envelope.Data.Total
		if total == 0 {
			total = envelope.Total
		}
		if total == 0 {
			total = len(items)
		}
		return total, items, nil
	}
	items := envelope.Items
	total := envelope.Total
	if total == 0 {
		total = len(items)
	}
	return total, items, nil
}

func (s *Session) Namespaces(ctx context.Context) ([]Namespace, error) {
	raw, err := s.endpointListV1V3(ctx, "/v1/console/namespaces", "/v3/admin/core/namespace/list", nil)
	if err != nil {
		return nil, safeError(err)
	}
	var out struct {
		Code int         `json:"code"`
		Data []Namespace `json:"data"`
	}
	if json.Unmarshal(raw, &out) != nil || (out.Code != 0 && out.Code != 200) {
		return nil, ErrProtocol
	}
	if s.authenticated() {
		visible := out.Data[:0]
		for _, namespace := range out.Data {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			readable, probeErr := s.namespaceReadable(ctx, namespace.ID)
			if probeErr != nil {
				return nil, probeErr
			}
			if readable {
				visible = append(visible, namespace)
			}
		}
		out.Data = visible
	}
	return out.Data, nil
}

func (s *Session) authenticated() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token != "" && !s.closed
}

func (s *Session) namespaceReadable(ctx context.Context, namespace string) (bool, error) {
	if _, _, err := s.ListConfigs(ctx, namespace, "", 1, 1); err != nil {
		if isNacosAccessDenied(err) {
			return false, nil
		}
		return false, err
	}
	if _, _, err := s.ListServices(ctx, namespace, "", "", 1, 1); err != nil {
		if isNacosAccessDenied(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func isNacosAccessDenied(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "403") || strings.Contains(message, "forbidden") || strings.Contains(message, "authorization failed") || strings.Contains(message, "access denied")
}
func (s *Session) CreateNamespace(ctx context.Context, id, name, description string) error {
	_, err := s.endpoint(ctx, http.MethodPost, "/v1/console/namespaces", url.Values{"customNamespaceId": {id}, "namespaceName": {name}, "namespaceDesc": {description}})
	if err != nil && isNacosCompatibilityFailure(err) {
		_, err = s.endpoint(ctx, http.MethodPost, "/v3/admin/core/namespace", url.Values{"namespaceId": {id}, "namespaceName": {name}, "namespaceDesc": {description}})
	}
	return safeError(err)
}
func (s *Session) UpdateNamespace(ctx context.Context, id, name, description string) error {
	_, err := s.endpoint(ctx, http.MethodPut, "/v1/console/namespaces", url.Values{"namespace": {id}, "namespaceShowName": {name}, "namespaceDesc": {description}})
	if err != nil && isNacosCompatibilityFailure(err) {
		_, err = s.endpoint(ctx, http.MethodPut, "/v3/admin/core/namespace", url.Values{"namespaceId": {id}, "namespaceName": {name}, "namespaceDesc": {description}})
	}
	return safeError(err)
}
func (s *Session) DeleteNamespace(ctx context.Context, id string) error {
	_, err := s.endpointV1V3(ctx, http.MethodDelete, "/v1/console/namespaces?namespaceId="+url.QueryEscape(id), "/v3/admin/core/namespace?namespaceId="+url.QueryEscape(id), nil)
	return safeError(err)
}

func nacosV3Namespace(tenant string) string {
	if tenant == "" {
		return "public"
	}
	return tenant
}

func (s *Session) ListConfigs(ctx context.Context, tenant, query string, page, size int) ([]ConfigItem, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 1000 {
		size = 100
	}
	q := url.Values{"search": {"blur"}, "dataId": {query}, "group": {""}, "tenant": {tenant}, "pageNo": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}}
	v3q := url.Values{"search": {"blur"}, "dataId": {query}, "groupName": {""}, "namespaceId": {nacosV3Namespace(tenant)}, "pageNo": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}}
	raw, err := s.endpoint(ctx, http.MethodGet, "/v1/cs/configs?"+q.Encode(), nil)
	if err != nil {
		if !isNacosCompatibilityFailure(err) {
			return nil, 0, safeError(err)
		}
		raw, err = s.endpoint(ctx, http.MethodGet, "/v3/admin/cs/config/list?"+v3q.Encode(), nil)
		if err != nil {
			return nil, 0, safeError(err)
		}
	}
	total, rows, err := parseNacosPaged(raw)
	if err != nil {
		return nil, 0, err
	}
	items := make([]ConfigItem, 0, len(rows))
	for _, row := range rows {
		var item struct {
			DataID      string `json:"dataId"`
			Group       string `json:"group"`
			GroupName   string `json:"groupName"`
			Tenant      string `json:"tenant"`
			NamespaceID string `json:"namespaceId"`
			Type        string `json:"type"`
			Md5         string `json:"md5"`
			Content     string `json:"content"`
		}
		if err := json.Unmarshal(row, &item); err != nil || item.DataID == "" {
			return nil, 0, ErrProtocol
		}
		group := item.Group
		if group == "" {
			group = item.GroupName
		}
		tenantID := item.Tenant
		if tenantID == "" {
			tenantID = item.NamespaceID
		}
		if tenantID == "public" && tenant == "" {
			tenantID = ""
		}
		items = append(items, ConfigItem{DataID: item.DataID, Group: group, Tenant: tenantID, Type: item.Type, Md5: item.Md5, Content: item.Content})
	}
	return items, total, nil
}

// SearchConfigContent scans the bounded configuration catalog for tenant and
// verifies each candidate against its current server content. Nacos 2.x does
// not expose DBX's content-search endpoint, so this is the compatible fallback
// used for that server family. It deliberately caps both page size and result
// count and honors cancellation between every network request.
func (s *Session) SearchConfigContent(ctx context.Context, tenant, query, group string, maxResults int) ([]ConfigContentMatch, error) {
	if ctx == nil || strings.TrimSpace(query) == "" || len([]rune(query)) > 1024 {
		return nil, ErrInvalid
	}
	if maxResults < 1 || maxResults > 10000 {
		maxResults = 10000
	}
	const pageSize = 500
	matches := make([]ConfigContentMatch, 0)
	seen := make(map[string]struct{})
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		items, total, err := s.ListConfigs(ctx, tenant, "", page, pageSize)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if group != "" && item.Group != group {
				continue
			}
			key := item.Tenant + "\x00" + item.Group + "\x00" + item.DataID
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			current, err := s.GetConfig(ctx, tenant, item.DataID, item.Group)
			if err != nil {
				return nil, err
			}
			offset := strings.Index(current.Content, query)
			if offset < 0 {
				continue
			}
			line := 1 + strings.Count(current.Content[:offset], "\n")
			start := strings.LastIndex(current.Content[:offset], "\n") + 1
			end := strings.Index(current.Content[offset:], "\n")
			if end < 0 {
				end = len(current.Content)
			} else {
				end += offset
			}
			matches = append(matches, ConfigContentMatch{
				DataID:  item.DataID,
				Group:   item.Group,
				Tenant:  tenant,
				Line:    line,
				Snippet: current.Content[start:end],
			})
			if len(matches) >= maxResults {
				return matches, nil
			}
		}
		if total <= 0 || page*pageSize >= total || len(items) < pageSize {
			break
		}
	}
	return matches, nil
}

// Dashboard returns the server status and authoritative catalog counts. The
// counts are fetched from the same live APIs used by the console, so a partial
// metrics response cannot be mistaken for a healthy zero-valued dashboard.
func (s *Session) Dashboard(ctx context.Context, tenant string) (DashboardSnapshot, error) {
	raw, err := s.endpoint(ctx, http.MethodGet, "/v1/ns/operator/metrics", nil)
	if err != nil {
		return DashboardSnapshot{}, safeError(err)
	}
	var metrics struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &metrics); err != nil {
		return DashboardSnapshot{}, ErrProtocol
	}
	namespaces, err := s.Namespaces(ctx)
	if err != nil {
		return DashboardSnapshot{}, err
	}
	_, configCount, err := s.ListConfigs(ctx, tenant, "", 1, 1)
	if err != nil {
		return DashboardSnapshot{}, err
	}
	_, serviceCount, err := s.ListServices(ctx, tenant, "", "", 1, 1)
	if err != nil {
		return DashboardSnapshot{}, err
	}
	return DashboardSnapshot{Status: metrics.Status, NamespaceCount: len(namespaces), ConfigCount: configCount, ServiceCount: serviceCount}, nil
}

func (s *Session) ListUsers(ctx context.Context, query string, page, size int) ([]UserInfo, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 500 {
		size = 100
	}
	q := url.Values{"search": {"blur"}, "username": {query}, "pageNo": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}}
	raw, err := s.endpointListV1V3(ctx, "/v1/auth/users", "/v3/auth/user/list", q)
	if err != nil {
		return nil, 0, safeError(err)
	}
	total, rows, err := parseNacosPaged(raw)
	if err != nil {
		return nil, 0, err
	}
	items := make([]UserInfo, 0, len(rows))
	for _, row := range rows {
		var item UserInfo
		if err := json.Unmarshal(row, &item); err != nil || item.Username == "" {
			return nil, 0, ErrProtocol
		}
		items = append(items, item)
	}
	return items, total, nil
}

func (s *Session) CreateUser(ctx context.Context, username, password string) error {
	if strings.TrimSpace(username) == "" || len([]rune(password)) < 6 || strings.ContainsAny(username, "\x00\r\n") {
		return ErrInvalid
	}
	_, err := s.endpointV1V3(ctx, http.MethodPost, "/v1/auth/users", "/v3/auth/user", url.Values{"username": {username}, "password": {password}})
	return safeError(err)
}

func (s *Session) UpdateUserPassword(ctx context.Context, username, password string) error {
	if strings.TrimSpace(username) == "" || len([]rune(password)) < 6 || strings.ContainsAny(username, "\x00\r\n") {
		return ErrInvalid
	}
	form := url.Values{"username": {username}, "newPassword": {password}}
	// Nacos 3.0's console password endpoint is marked identity-only and can
	// re-authenticate same-user changes from request credentials. Keep the
	// opening password in memory for that compatibility fallback. Nacos 2
	// ignores the extra field.
	s.mu.Lock()
	currentPassword, currentUsername := s.password, s.username
	s.mu.Unlock()
	if currentPassword != "" {
		form.Set("password", currentPassword)
	}
	var err error
	// Newer Nacos 3 releases correctly refresh the admin role from the bearer
	// token. Try that path first. Older 3.0 releases have an upstream bug in
	// this identity-only endpoint, so a same-user password update can still
	// fall back to the credential form.
	_, err = s.endpointV1V3(ctx, http.MethodPut, "/v1/auth/users", "/v3/auth/user", form)
	if err != nil && currentPassword != "" && currentUsername == username && isNacosCompatibilityFailure(err) {
		_, err = s.endpointWithoutAuth(ctx, http.MethodPut, "/v1/auth/users", form)
		if err != nil && isNacosCompatibilityFailure(err) {
			_, err = s.endpointWithoutAuth(ctx, http.MethodPut, "/v3/auth/user", form)
		}
	}
	if err == nil && currentUsername == username {
		s.mu.Lock()
		if !s.closed {
			s.password = password
		}
		s.mu.Unlock()
	}
	return safeError(err)
}

func (s *Session) DeleteUser(ctx context.Context, username string) error {
	if strings.TrimSpace(username) == "" || strings.ContainsAny(username, "\x00\r\n") {
		return ErrInvalid
	}
	_, err := s.endpointV1V3(ctx, http.MethodDelete, "/v1/auth/users?username="+url.QueryEscape(username), "/v3/auth/user?username="+url.QueryEscape(username), nil)
	return safeError(err)
}

func (s *Session) ListRoles(ctx context.Context, username, role string, page, size int) ([]RoleBinding, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 500 {
		size = 100
	}
	q := url.Values{"search": {"blur"}, "username": {username}, "role": {role}, "pageNo": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}}
	raw, err := s.endpointListV1V3(ctx, "/v1/auth/roles", "/v3/auth/role/list", q)
	if err != nil {
		return nil, 0, safeError(err)
	}
	total, rows, err := parseNacosPaged(raw)
	if err != nil {
		return nil, 0, err
	}
	items := make([]RoleBinding, 0, len(rows))
	for _, row := range rows {
		var item RoleBinding
		if err := json.Unmarshal(row, &item); err != nil || item.Username == "" || item.Role == "" {
			return nil, 0, ErrProtocol
		}
		items = append(items, item)
	}
	return items, total, nil
}

func (s *Session) AssignRole(ctx context.Context, username, role string) error {
	if strings.TrimSpace(username) == "" || strings.TrimSpace(role) == "" || strings.ContainsAny(username+role, "\x00\r\n") {
		return ErrInvalid
	}
	_, err := s.endpointV1V3(ctx, http.MethodPost, "/v1/auth/roles", "/v3/auth/role", url.Values{"username": {username}, "role": {role}})
	return safeError(err)
}
func (s *Session) RemoveRole(ctx context.Context, username, role string) error {
	if strings.TrimSpace(username) == "" || strings.TrimSpace(role) == "" || strings.ContainsAny(username+role, "\x00\r\n") {
		return ErrInvalid
	}
	q := url.Values{"username": {username}, "role": {role}}
	_, err := s.endpointV1V3(ctx, http.MethodDelete, "/v1/auth/roles?"+q.Encode(), "/v3/auth/role?"+q.Encode(), nil)
	return safeError(err)
}

func (s *Session) ListPermissions(ctx context.Context, role, resource string, page, size int) ([]Permission, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 500 {
		size = 100
	}
	q := url.Values{"search": {"blur"}, "role": {role}, "resource": {resource}, "pageNo": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}}
	raw, err := s.endpointListV1V3(ctx, "/v1/auth/permissions", "/v3/auth/permission/list", q)
	if err != nil {
		return nil, 0, safeError(err)
	}
	total, rows, err := parseNacosPaged(raw)
	if err != nil {
		return nil, 0, err
	}
	items := make([]Permission, 0, len(rows))
	for _, row := range rows {
		var item Permission
		if err := json.Unmarshal(row, &item); err != nil || item.Role == "" || item.Resource == "" || item.Action == "" {
			return nil, 0, ErrProtocol
		}
		items = append(items, item)
	}
	return items, total, nil
}

func (s *Session) GrantPermission(ctx context.Context, role, resource, action string) error {
	if strings.TrimSpace(role) == "" || strings.TrimSpace(resource) == "" || (action != "r" && action != "w" && action != "rw") || strings.ContainsAny(role+resource, "\x00\r\n") {
		return ErrInvalid
	}
	_, err := s.endpointV1V3(ctx, http.MethodPost, "/v1/auth/permissions", "/v3/auth/permission", url.Values{"role": {role}, "resource": {resource}, "action": {action}})
	return safeError(err)
}
func (s *Session) RevokePermission(ctx context.Context, role, resource, action string) error {
	if strings.TrimSpace(role) == "" || strings.TrimSpace(resource) == "" || (action != "r" && action != "w" && action != "rw") || strings.ContainsAny(role+resource, "\x00\r\n") {
		return ErrInvalid
	}
	q := url.Values{"role": {role}, "resource": {resource}, "action": {action}}
	_, err := s.endpointV1V3(ctx, http.MethodDelete, "/v1/auth/permissions?"+q.Encode(), "/v3/auth/permission?"+q.Encode(), nil)
	return safeError(err)
}
func (s *Session) GetConfig(ctx context.Context, tenant, dataID, group string) (ConfigItem, error) {
	q := url.Values{"tenant": {tenant}, "dataId": {dataID}, "group": {group}}
	raw, err := s.endpoint(ctx, http.MethodGet, "/v1/cs/configs?"+q.Encode(), nil)
	if err != nil {
		if isNacosCompatibilityFailure(err) {
			v3q := url.Values{"namespaceId": {nacosV3Namespace(tenant)}, "dataId": {dataID}, "groupName": {group}}
			v3raw, v3err := s.endpoint(ctx, http.MethodGet, "/v3/admin/cs/config?"+v3q.Encode(), nil)
			if v3err == nil {
				var envelope struct {
					Code int `json:"code"`
					Data struct {
						Content string `json:"content"`
						Value   string `json:"value"`
						Type    string `json:"type"`
					} `json:"data"`
				}
				if json.Unmarshal(v3raw, &envelope) == nil && (envelope.Code == 0 || envelope.Code == 200) {
					content := envelope.Data.Content
					if content == "" {
						content = envelope.Data.Value
					}
					return ConfigItem{DataID: dataID, Group: group, Tenant: tenant, Content: content, Type: envelope.Data.Type}, nil
				}
				return ConfigItem{}, ErrProtocol
			}
		}
		// Nacos 2.4's console API can return 404 for a tenant-scoped direct
		// read while the same item is visible through the paged config API.
		// Use that API as a bounded read fallback instead of reporting a false
		// absence during the server's namespace index refresh.
		items, _, listErr := s.ListConfigs(ctx, tenant, dataID, 1, 100)
		if listErr != nil {
			return ConfigItem{}, safeError(err)
		}
		for _, item := range items {
			if item.DataID == dataID && (group == "" || item.Group == group) {
				return item, nil
			}
		}
		return ConfigItem{}, safeError(err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		v3q := url.Values{"namespaceId": {nacosV3Namespace(tenant)}, "dataId": {dataID}, "groupName": {group}}
		if v3raw, v3err := s.endpoint(ctx, http.MethodGet, "/v3/admin/cs/config?"+v3q.Encode(), nil); v3err == nil {
			var envelope struct {
				Code int `json:"code"`
				Data struct {
					Content string `json:"content"`
					Value   string `json:"value"`
					Type    string `json:"type"`
				} `json:"data"`
			}
			if json.Unmarshal(v3raw, &envelope) == nil && (envelope.Code == 0 || envelope.Code == 200) {
				content := envelope.Data.Content
				if content == "" {
					content = envelope.Data.Value
				}
				return ConfigItem{DataID: dataID, Group: group, Tenant: tenant, Content: content, Type: envelope.Data.Type}, nil
			}
		}
	}
	return ConfigItem{DataID: dataID, Group: group, Tenant: tenant, Content: string(raw)}, nil
}
func (s *Session) PublishConfig(ctx context.Context, item ConfigItem) error {
	form := url.Values{"dataId": {item.DataID}, "group": {item.Group}, "tenant": {item.Tenant}, "content": {item.Content}, "type": {item.Type}}
	_, err := s.endpoint(ctx, http.MethodPost, "/v1/cs/configs", form)
	if err != nil && isNacosCompatibilityFailure(err) {
		v3form := url.Values{"dataId": {item.DataID}, "groupName": {item.Group}, "namespaceId": {nacosV3Namespace(item.Tenant)}, "content": {item.Content}, "type": {item.Type}}
		_, err = s.endpoint(ctx, http.MethodPost, "/v3/admin/cs/config", v3form)
	}
	return safeError(err)
}
func (s *Session) DeleteConfig(ctx context.Context, tenant, dataID, group string) error {
	q := url.Values{"tenant": {tenant}, "dataId": {dataID}, "group": {group}}
	_, err := s.endpoint(ctx, http.MethodDelete, "/v1/cs/configs?"+q.Encode(), nil)
	if err != nil && isNacosCompatibilityFailure(err) {
		v3q := url.Values{"namespaceId": {nacosV3Namespace(tenant)}, "dataId": {dataID}, "groupName": {group}}
		_, err = s.endpoint(ctx, http.MethodDelete, "/v3/admin/cs/config?"+v3q.Encode(), nil)
	}
	return safeError(err)
}

func (s *Session) ListConfigHistory(ctx context.Context, tenant, dataID, group string, page, size int) ([]ConfigHistory, error) {
	if strings.TrimSpace(dataID) == "" {
		return nil, ErrInvalid
	}
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 1000 {
		size = 100
	}
	q := url.Values{"dataId": {dataID}, "group": {group}, "tenant": {tenant}, "pageNo": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}}
	raw, err := s.endpoint(ctx, http.MethodGet, "/v1/cs/history/configs?"+q.Encode(), nil)
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 410") {
			return s.listConfigHistoryV3(ctx, tenant, dataID, group, page, size)
		}
		return nil, safeError(err)
	}
	var out []ConfigHistory
	if len(strings.TrimSpace(string(raw))) == 0 {
		return out, nil
	}
	if json.Unmarshal(raw, &out) != nil {
		return nil, ErrProtocol
	}
	return out, nil
}

func (s *Session) listConfigHistoryV3(ctx context.Context, tenant, dataID, group string, page, size int) ([]ConfigHistory, error) {
	namespace := tenant
	if namespace == "" {
		namespace = "public"
	}
	q := url.Values{"dataId": {dataID}, "groupName": {group}, "namespaceId": {namespace}, "pageNo": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}}
	raw, err := s.endpoint(ctx, http.MethodGet, "/v3/admin/cs/history/configs?"+q.Encode(), nil)
	if err != nil {
		return nil, safeError(err)
	}
	var envelope struct {
		Code int `json:"code"`
		Data []struct {
			ID           string `json:"id"`
			DataID       string `json:"dataId"`
			Group        string `json:"groupName"`
			Tenant       string `json:"namespaceId"`
			Type         string `json:"type"`
			LastModified int64  `json:"modifyTime"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Code != 0 {
		return nil, ErrProtocol
	}
	out := make([]ConfigHistory, len(envelope.Data))
	for i, item := range envelope.Data {
		out[i] = ConfigHistory{ID: item.ID, DataID: item.DataID, Group: item.Group, Tenant: item.Tenant, Type: item.Type, LastModified: item.LastModified}
	}
	return out, nil
}

func (s *Session) GetConfigHistory(ctx context.Context, tenant, dataID, group, historyID string) (ConfigItem, error) {
	if strings.TrimSpace(dataID) == "" || strings.TrimSpace(historyID) == "" {
		return ConfigItem{}, ErrInvalid
	}
	q := url.Values{"dataId": {dataID}, "group": {group}, "tenant": {tenant}, "nid": {historyID}}
	raw, err := s.endpoint(ctx, http.MethodGet, "/v1/cs/history?"+q.Encode(), nil)
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 410") {
			return s.getConfigHistoryV3(ctx, tenant, dataID, group, historyID)
		}
		return ConfigItem{}, safeError(err)
	}
	item := ConfigItem{DataID: dataID, Group: group, Tenant: tenant}
	if len(raw) == 0 {
		return item, nil
	}
	var structured struct {
		Content string `json:"content"`
		Type    string `json:"type"`
	}
	if json.Unmarshal(raw, &structured) == nil && (structured.Content != "" || structured.Type != "") {
		item.Content, item.Type = structured.Content, structured.Type
		return item, nil
	}
	item.Content = string(raw)
	return item, nil
}

func (s *Session) getConfigHistoryV3(ctx context.Context, tenant, dataID, group, historyID string) (ConfigItem, error) {
	namespace := tenant
	if namespace == "" {
		namespace = "public"
	}
	q := url.Values{"dataId": {dataID}, "groupName": {group}, "namespaceId": {namespace}, "nid": {historyID}}
	raw, err := s.endpoint(ctx, http.MethodGet, "/v3/admin/cs/history?"+q.Encode(), nil)
	if err != nil {
		return ConfigItem{}, safeError(err)
	}
	var envelope struct {
		Code int `json:"code"`
		Data struct {
			Content string `json:"content"`
			Type    string `json:"type"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Code != 0 {
		return ConfigItem{}, ErrProtocol
	}
	return ConfigItem{DataID: dataID, Group: group, Tenant: tenant, Content: envelope.Data.Content, Type: envelope.Data.Type}, nil
}

func (s *Session) ListServices(ctx context.Context, tenant, group, query string, page, size int) ([]ServiceInfo, int, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 1000 {
		size = 100
	}
	q := url.Values{"pageNo": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}, "groupName": {group}, "namespaceId": {tenant}, "selector": {""}}
	if query != "" {
		q.Set("serviceNameParam", query)
	}
	raw, err := s.endpoint(ctx, http.MethodGet, "/v1/ns/service/list?"+q.Encode(), nil)
	if err != nil {
		if !isNacosCompatibilityFailure(err) {
			return nil, 0, safeError(err)
		}
		v3q := url.Values{"pageNo": {strconv.Itoa(page)}, "pageSize": {strconv.Itoa(size)}, "groupName": {group}, "namespaceId": {nacosV3Namespace(tenant)}}
		if query != "" {
			v3q.Set("serviceNameParam", query)
		}
		raw, err = s.endpoint(ctx, http.MethodGet, "/v3/admin/ns/service/list?"+v3q.Encode(), nil)
		if err != nil {
			return nil, 0, safeError(err)
		}
	}
	var out struct {
		Count int      `json:"count"`
		Doms  []string `json:"doms"`
		Data  *struct {
			Count     int      `json:"count"`
			Doms      []string `json:"doms"`
			PageItems []struct {
				Name      string `json:"name"`
				GroupName string `json:"groupName"`
			} `json:"pageItems"`
			Services []struct {
				Name        string `json:"name"`
				ServiceName string `json:"serviceName"`
				GroupName   string `json:"groupName"`
			} `json:"serviceList"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return nil, 0, ErrProtocol
	}
	if out.Data != nil {
		out.Count, out.Doms = out.Data.Count, out.Data.Doms
		if len(out.Doms) == 0 {
			for _, item := range out.Data.PageItems {
				if item.Name != "" {
					out.Doms = append(out.Doms, item.Name)
				}
			}
		}
		if len(out.Doms) == 0 {
			for _, item := range out.Data.Services {
				name := item.Name
				if name == "" {
					name = item.ServiceName
				}
				if name != "" {
					out.Doms = append(out.Doms, name)
				}
			}
		}
		if out.Count == 0 {
			out.Count = len(out.Doms)
		}
	}
	items := make([]ServiceInfo, len(out.Doms))
	for i, name := range out.Doms {
		if group == "" {
			items[i] = ServiceInfo{Name: name}
			continue
		}
		details, err := s.GetService(ctx, tenant, group, name)
		if err != nil {
			return nil, 0, err
		}
		items[i] = ServiceInfo{
			Name:             details.Name,
			GroupName:        details.GroupName,
			ProtectThreshold: details.ProtectThreshold,
			Metadata:         details.Metadata,
		}
		items[i].Name = name
		if items[i].GroupName == "" {
			items[i].GroupName = group
		}
	}
	return items, out.Count, nil
}
func (s *Session) ListInstances(ctx context.Context, tenant, group, service string, healthyOnly bool) ([]InstanceInfo, error) {
	q := url.Values{"serviceName": {service}, "groupName": {group}, "namespaceId": {tenant}, "healthyOnly": {strconv.FormatBool(healthyOnly)}}
	raw, err := s.endpoint(ctx, http.MethodGet, "/v1/ns/instance/list?"+q.Encode(), nil)
	if err != nil {
		if !isNacosCompatibilityFailure(err) {
			return nil, safeError(err)
		}
		v3q := url.Values{"serviceName": {service}, "groupName": {group}, "namespaceId": {nacosV3Namespace(tenant)}, "healthyOnly": {strconv.FormatBool(healthyOnly)}}
		raw, err = s.endpoint(ctx, http.MethodGet, "/v3/admin/ns/instance/list?"+v3q.Encode(), nil)
		if err != nil {
			return nil, safeError(err)
		}
	}
	var out struct {
		Hosts []InstanceInfo  `json:"hosts"`
		Data  json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return nil, ErrProtocol
	}
	if len(out.Hosts) == 0 && len(out.Data) > 0 {
		var wrapped struct {
			Hosts []InstanceInfo `json:"hosts"`
		}
		if json.Unmarshal(out.Data, &wrapped) == nil && len(wrapped.Hosts) > 0 {
			out.Hosts = wrapped.Hosts
		} else {
			_ = json.Unmarshal(out.Data, &out.Hosts)
		}
	}
	return out.Hosts, nil
}
func serviceForm(tenant, group, service string, protectThreshold float64, metadata map[string]string) url.Values {
	form := url.Values{"serviceName": {service}, "groupName": {group}, "namespaceId": {tenant}}
	if protectThreshold >= 0 {
		form.Set("protectThreshold", strconv.FormatFloat(protectThreshold, 'f', -1, 64))
	}
	if len(metadata) > 0 {
		raw, _ := json.Marshal(metadata)
		form.Set("metadata", string(raw))
	}
	return form
}

func (s *Session) CreateService(ctx context.Context, tenant, group, service string, protectThreshold float64, metadata map[string]string) error {
	if strings.TrimSpace(service) == "" || protectThreshold < 0 || protectThreshold > 1 {
		return ErrInvalid
	}
	form := serviceForm(tenant, group, service, protectThreshold, metadata)
	_, err := s.endpoint(ctx, http.MethodPost, "/v1/ns/service", form)
	if err != nil && isNacosCompatibilityFailure(err) {
		form.Set("namespaceId", nacosV3Namespace(tenant))
		_, err = s.endpoint(ctx, http.MethodPost, "/v3/admin/ns/service", form)
	}
	return safeError(err)
}

func (s *Session) UpdateService(ctx context.Context, tenant, group, service string, protectThreshold float64, metadata map[string]string) error {
	if strings.TrimSpace(service) == "" || protectThreshold < 0 || protectThreshold > 1 {
		return ErrInvalid
	}
	form := serviceForm(tenant, group, service, protectThreshold, metadata)
	_, err := s.endpoint(ctx, http.MethodPut, "/v1/ns/service", form)
	if err != nil && isNacosCompatibilityFailure(err) {
		form.Set("namespaceId", nacosV3Namespace(tenant))
		_, err = s.endpoint(ctx, http.MethodPut, "/v3/admin/ns/service", form)
	}
	return safeError(err)
}

func (s *Session) GetService(ctx context.Context, tenant, group, service string) (ServiceDetails, error) {
	if strings.TrimSpace(service) == "" {
		return ServiceDetails{}, ErrInvalid
	}
	q := url.Values{"serviceName": {service}, "groupName": {group}, "namespaceId": {tenant}}
	raw, err := s.endpoint(ctx, http.MethodGet, "/v1/ns/service?"+q.Encode(), nil)
	if err != nil {
		if !isNacosCompatibilityFailure(err) {
			return ServiceDetails{}, safeError(err)
		}
		q.Set("namespaceId", nacosV3Namespace(tenant))
		raw, err = s.endpoint(ctx, http.MethodGet, "/v3/admin/ns/service?"+q.Encode(), nil)
		if err != nil {
			return ServiceDetails{}, safeError(err)
		}
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	var out ServiceDetails
	if json.Unmarshal(raw, &out) != nil {
		return ServiceDetails{}, ErrProtocol
	}
	_ = json.Unmarshal(raw, &envelope)
	if out.Name == "" && len(envelope.Data) > 0 {
		_ = json.Unmarshal(envelope.Data, &out)
	}
	if out.Name == "" {
		q.Set("namespaceId", nacosV3Namespace(tenant))
		v3raw, v3err := s.endpoint(ctx, http.MethodGet, "/v3/admin/ns/service?"+q.Encode(), nil)
		if v3err != nil {
			return ServiceDetails{}, safeError(v3err)
		}
		var v3envelope struct {
			Data struct {
				Name             string            `json:"name"`
				ServiceName      string            `json:"serviceName"`
				GroupName        string            `json:"groupName"`
				NamespaceID      string            `json:"namespaceId"`
				ProtectThreshold float64           `json:"protectThreshold"`
				Metadata         map[string]string `json:"metadata"`
			} `json:"data"`
		}
		if json.Unmarshal(v3raw, &v3envelope) != nil {
			return ServiceDetails{}, ErrProtocol
		}
		out.Name = v3envelope.Data.Name
		if out.Name == "" {
			out.Name = v3envelope.Data.ServiceName
		}
		out.GroupName = v3envelope.Data.GroupName
		out.NamespaceID = v3envelope.Data.NamespaceID
		out.ProtectThreshold = v3envelope.Data.ProtectThreshold
		out.Metadata = v3envelope.Data.Metadata
		if out.Name == "" {
			return ServiceDetails{}, ErrProtocol
		}
	}
	return out, nil
}

func (s *Session) DeleteService(ctx context.Context, tenant, group, service string) error {
	if strings.TrimSpace(service) == "" {
		return ErrInvalid
	}
	q := url.Values{"serviceName": {service}, "groupName": {group}, "namespaceId": {tenant}}
	_, err := s.endpoint(ctx, http.MethodDelete, "/v1/ns/service?"+q.Encode(), nil)
	if err != nil && isNacosCompatibilityFailure(err) {
		q.Set("namespaceId", nacosV3Namespace(tenant))
		_, err = s.endpoint(ctx, http.MethodDelete, "/v3/admin/ns/service?"+q.Encode(), nil)
	}
	return safeError(err)
}

func instanceForm(tenant, group, service, ip string, port int, weight float64, enabled, healthy bool, cluster string, metadata map[string]string) url.Values {
	form := url.Values{"serviceName": {service}, "groupName": {group}, "namespaceId": {tenant}, "ip": {ip}, "port": {strconv.Itoa(port)}, "weight": {strconv.FormatFloat(weight, 'f', -1, 64)}, "enabled": {strconv.FormatBool(enabled)}, "healthy": {strconv.FormatBool(healthy)}, "ephemeral": {"false"}}
	if cluster != "" {
		form.Set("clusterName", cluster)
	}
	if len(metadata) > 0 {
		raw, _ := json.Marshal(metadata)
		form.Set("metadata", string(raw))
	}
	return form
}

func (s *Session) RegisterInstance(ctx context.Context, tenant, group, service, ip string, port int, metadata map[string]string) error {
	if strings.TrimSpace(service) == "" || strings.TrimSpace(ip) == "" || port < 1 || port > 65535 {
		return ErrInvalid
	}
	form := instanceForm(tenant, group, service, ip, port, 1, true, true, "", metadata)
	_, err := s.endpoint(ctx, http.MethodPost, "/v1/ns/instance", form)
	if err != nil && isNacosCompatibilityFailure(err) {
		form.Set("namespaceId", nacosV3Namespace(tenant))
		_, err = s.endpoint(ctx, http.MethodPost, "/v3/admin/ns/instance", form)
	}
	return safeError(err)
}

func (s *Session) UpdateInstance(ctx context.Context, tenant, group, service, ip string, port int, weight float64, enabled, healthy bool, cluster string, metadata map[string]string) error {
	if strings.TrimSpace(service) == "" || strings.TrimSpace(ip) == "" || port < 1 || port > 65535 || weight < 0 {
		return ErrInvalid
	}
	form := instanceForm(tenant, group, service, ip, port, weight, enabled, healthy, cluster, metadata)
	_, err := s.endpoint(ctx, http.MethodPut, "/v1/ns/instance", form)
	if err != nil && isNacosCompatibilityFailure(err) {
		form.Set("namespaceId", nacosV3Namespace(tenant))
		// The partial endpoint is limited to ephemeral instances. The public
		// API accepts persistent instances too, so use the full v3 update here
		// to preserve the registration mode and make weight/metadata changes
		// observable for both kinds of instance.
		_, err = s.endpoint(ctx, http.MethodPut, "/v3/admin/ns/instance", form)
	}
	return safeError(err)
}

func (s *Session) DeregisterInstance(ctx context.Context, tenant, group, service, ip string, port int) error {
	if strings.TrimSpace(service) == "" || strings.TrimSpace(ip) == "" || port < 1 || port > 65535 {
		return ErrInvalid
	}
	q := url.Values{"serviceName": {service}, "groupName": {group}, "namespaceId": {tenant}, "ip": {ip}, "port": {strconv.Itoa(port)}, "ephemeral": {"false"}}
	_, err := s.endpoint(ctx, http.MethodDelete, "/v1/ns/instance?"+q.Encode(), nil)
	if err != nil && isNacosCompatibilityFailure(err) {
		q.Set("namespaceId", nacosV3Namespace(tenant))
		_, err = s.endpoint(ctx, http.MethodDelete, "/v3/admin/ns/instance?"+q.Encode(), nil)
	}
	return safeError(err)
}
