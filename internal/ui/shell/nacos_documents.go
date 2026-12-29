package shell

import (
	"context"

	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	nacossvc "github.com/nyakang/nyadb/internal/services/nacos"
	"github.com/nyakang/nyadb/internal/ui/nacosworkspace"
)

func (s *State) nacosWorkspaceDependencies() nacosworkspace.Dependencies {
	return nacosworkspace.Dependencies{
		ProviderFor: func(id int64) (nacosworkspace.Provider, error) {
			if s.runtime == nil {
				return nil, contract.ErrRevoked
			}
			raw, err := s.runtime.Underlying(id)
			if err != nil {
				return nil, err
			}
			for _, p := range s.navigation.Profiles() {
				if p.ID == id && p.Kind == connections.Nacos {
					if session, ok := raw.(*nacossvc.Session); ok {
						return nacosWorkspaceProvider{session}, nil
					}
				}
			}
			return nil, contract.ErrRevoked
		},
		ProfileName: s.profileName,
	}
}

type nacosWorkspaceProvider struct{ session *nacossvc.Session }

func (p nacosWorkspaceProvider) Namespaces(ctx context.Context) ([]nacosworkspace.Namespace, error) {
	in, err := p.session.Namespaces(ctx)
	out := make([]nacosworkspace.Namespace, len(in))
	for i, n := range in {
		out[i] = nacosworkspace.Namespace{ID: n.ID, Name: n.Name}
	}
	return out, err
}
func (p nacosWorkspaceProvider) CreateNamespace(ctx context.Context, id, name, description string) error {
	return p.session.CreateNamespace(ctx, id, name, description)
}
func (p nacosWorkspaceProvider) UpdateNamespace(ctx context.Context, id, name, description string) error {
	return p.session.UpdateNamespace(ctx, id, name, description)
}
func (p nacosWorkspaceProvider) DeleteNamespace(ctx context.Context, id string) error {
	return p.session.DeleteNamespace(ctx, id)
}

func (p nacosWorkspaceProvider) ListConfigs(ctx context.Context, tenant, query string, page, size int) ([]nacosworkspace.Config, int, error) {
	in, total, err := p.session.ListConfigs(ctx, tenant, query, page, size)
	out := make([]nacosworkspace.Config, len(in))
	for i, item := range in {
		out[i] = nacosworkspace.Config{DataID: item.DataID, Group: item.Group, Tenant: item.Tenant, Content: item.Content, Type: item.Type}
	}
	return out, total, err
}
func (p nacosWorkspaceProvider) SearchConfigContent(ctx context.Context, tenant, query, group string, maxResults int) ([]nacosworkspace.ContentMatch, error) {
	in, err := p.session.SearchConfigContent(ctx, tenant, query, group, maxResults)
	out := make([]nacosworkspace.ContentMatch, len(in))
	for i, match := range in {
		out[i] = nacosworkspace.ContentMatch{DataID: match.DataID, Group: match.Group, Tenant: match.Tenant, Line: match.Line, Snippet: match.Snippet}
	}
	return out, err
}
func (p nacosWorkspaceProvider) Dashboard(ctx context.Context, tenant string) (nacosworkspace.Dashboard, error) {
	in, err := p.session.Dashboard(ctx, tenant)
	return nacosworkspace.Dashboard{Status: in.Status, NamespaceCount: in.NamespaceCount, ConfigCount: in.ConfigCount, ServiceCount: in.ServiceCount}, err
}
func (p nacosWorkspaceProvider) ListUsers(ctx context.Context, query string, page, size int) ([]nacosworkspace.User, int, error) {
	in, total, err := p.session.ListUsers(ctx, query, page, size)
	out := make([]nacosworkspace.User, len(in))
	for i, user := range in {
		out[i] = nacosworkspace.User{Username: user.Username}
	}
	return out, total, err
}
func (p nacosWorkspaceProvider) CreateUser(ctx context.Context, username, password string) error {
	return p.session.CreateUser(ctx, username, password)
}
func (p nacosWorkspaceProvider) UpdateUserPassword(ctx context.Context, username, password string) error {
	return p.session.UpdateUserPassword(ctx, username, password)
}
func (p nacosWorkspaceProvider) DeleteUser(ctx context.Context, username string) error {
	return p.session.DeleteUser(ctx, username)
}
func (p nacosWorkspaceProvider) ListRoles(ctx context.Context, username, role string, page, size int) ([]nacosworkspace.RoleBinding, int, error) {
	in, total, err := p.session.ListRoles(ctx, username, role, page, size)
	out := make([]nacosworkspace.RoleBinding, len(in))
	for i, binding := range in {
		out[i] = nacosworkspace.RoleBinding{Role: binding.Role, Username: binding.Username}
	}
	return out, total, err
}
func (p nacosWorkspaceProvider) AssignRole(ctx context.Context, username, role string) error {
	return p.session.AssignRole(ctx, username, role)
}
func (p nacosWorkspaceProvider) RemoveRole(ctx context.Context, username, role string) error {
	return p.session.RemoveRole(ctx, username, role)
}
func (p nacosWorkspaceProvider) ListPermissions(ctx context.Context, role, resource string, page, size int) ([]nacosworkspace.Permission, int, error) {
	in, total, err := p.session.ListPermissions(ctx, role, resource, page, size)
	out := make([]nacosworkspace.Permission, len(in))
	for i, permission := range in {
		out[i] = nacosworkspace.Permission{Role: permission.Role, Resource: permission.Resource, Action: permission.Action}
	}
	return out, total, err
}
func (p nacosWorkspaceProvider) GrantPermission(ctx context.Context, role, resource, action string) error {
	return p.session.GrantPermission(ctx, role, resource, action)
}
func (p nacosWorkspaceProvider) RevokePermission(ctx context.Context, role, resource, action string) error {
	return p.session.RevokePermission(ctx, role, resource, action)
}
func (p nacosWorkspaceProvider) ListConfigHistory(ctx context.Context, tenant, dataID, group string, page, size int) ([]nacosworkspace.History, error) {
	in, err := p.session.ListConfigHistory(ctx, tenant, dataID, group, page, size)
	out := make([]nacosworkspace.History, len(in))
	for i, item := range in {
		out[i] = nacosworkspace.History{ID: item.ID, DataID: item.DataID, Group: item.Group, Type: item.Type, LastModified: item.LastModified}
	}
	return out, err
}
func (p nacosWorkspaceProvider) PublishConfig(ctx context.Context, item nacosworkspace.Config) error {
	return p.session.PublishConfig(ctx, nacossvc.ConfigItem{DataID: item.DataID, Group: item.Group, Tenant: item.Tenant, Content: item.Content, Type: item.Type})
}
func (p nacosWorkspaceProvider) DeleteConfig(ctx context.Context, tenant, dataID, group string) error {
	return p.session.DeleteConfig(ctx, tenant, dataID, group)
}
func (p nacosWorkspaceProvider) ListServices(ctx context.Context, tenant, group, query string, page, size int) ([]nacosworkspace.Service, int, error) {
	in, total, err := p.session.ListServices(ctx, tenant, group, query, page, size)
	out := make([]nacosworkspace.Service, len(in))
	for i, svc := range in {
		out[i] = nacosworkspace.Service{Name: svc.Name, Group: svc.GroupName, ProtectThreshold: svc.ProtectThreshold, Metadata: svc.Metadata}
	}
	return out, total, err
}
func (p nacosWorkspaceProvider) CreateService(ctx context.Context, tenant, group, service string, threshold float64, metadata map[string]string) error {
	return p.session.CreateService(ctx, tenant, group, service, threshold, metadata)
}
func (p nacosWorkspaceProvider) UpdateService(ctx context.Context, tenant, group, service string, threshold float64, metadata map[string]string) error {
	return p.session.UpdateService(ctx, tenant, group, service, threshold, metadata)
}
func (p nacosWorkspaceProvider) DeleteService(ctx context.Context, tenant, group, service string) error {
	return p.session.DeleteService(ctx, tenant, group, service)
}
func (p nacosWorkspaceProvider) ListInstances(ctx context.Context, tenant, group, service string, healthyOnly bool) ([]nacosworkspace.Instance, error) {
	in, err := p.session.ListInstances(ctx, tenant, group, service, healthyOnly)
	out := make([]nacosworkspace.Instance, len(in))
	for i, item := range in {
		out[i] = nacosworkspace.Instance{IP: item.IP, Port: item.Port, Weight: item.Weight, Healthy: item.Healthy, Enabled: item.Enabled}
	}
	return out, err
}
func (p nacosWorkspaceProvider) RegisterInstance(ctx context.Context, tenant, group, service, ip string, port int, metadata map[string]string) error {
	return p.session.RegisterInstance(ctx, tenant, group, service, ip, port, metadata)
}
func (p nacosWorkspaceProvider) UpdateInstance(ctx context.Context, tenant, group, service, ip string, port int, weight float64, enabled, healthy bool, cluster string, metadata map[string]string) error {
	return p.session.UpdateInstance(ctx, tenant, group, service, ip, port, weight, enabled, healthy, cluster, metadata)
}
func (p nacosWorkspaceProvider) DeregisterInstance(ctx context.Context, tenant, group, service, ip string, port int) error {
	return p.session.DeregisterInstance(ctx, tenant, group, service, ip, port)
}

func (s *State) OpenNacosConsole(profileID int64) bool {
	if s.nacosWorkspace == nil || profileID <= 0 {
		return false
	}
	for _, tab := range s.tabs {
		if tab.kind == tabNacos && tab.profileID() == profileID {
			s.selectTab(tab.id)
			return true
		}
	}
	d, err := s.nacosWorkspace.Open(profileID)
	if err != nil {
		s.status = "Nacos 控制台无法打开：" + err.Error()
		return false
	}
	s.nextTabID++
	t := &tab{id: s.nextTabID, kind: tabNacos, title: d.Name(), nacos: d}
	s.tabs = append(s.tabs, t)
	s.selectTab(t.id)
	return true
}
