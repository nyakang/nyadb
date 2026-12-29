package nacosworkspace

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

type Namespace struct{ ID, Name string }
type Config struct{ DataID, Group, Tenant, Content, Type string }
type History struct {
	ID, DataID, Group, Type string
	LastModified            int64
}
type ContentMatch struct {
	DataID, Group, Tenant, Snippet string
	Line                           int
}
type Dashboard struct {
	Status                                    string
	NamespaceCount, ConfigCount, ServiceCount int
}
type User struct{ Username string }
type RoleBinding struct{ Role, Username string }
type Permission struct{ Role, Resource, Action string }
type Service struct {
	Name, Group      string
	ProtectThreshold float64
	Metadata         map[string]string
}
type Instance struct {
	IP               string
	Port             uint64
	Weight           float64
	Healthy, Enabled bool
}

type Provider interface {
	Namespaces(context.Context) ([]Namespace, error)
	CreateNamespace(context.Context, string, string, string) error
	UpdateNamespace(context.Context, string, string, string) error
	DeleteNamespace(context.Context, string) error
	ListConfigs(context.Context, string, string, int, int) ([]Config, int, error)
	SearchConfigContent(context.Context, string, string, string, int) ([]ContentMatch, error)
	Dashboard(context.Context, string) (Dashboard, error)
	ListUsers(context.Context, string, int, int) ([]User, int, error)
	CreateUser(context.Context, string, string) error
	UpdateUserPassword(context.Context, string, string) error
	DeleteUser(context.Context, string) error
	ListRoles(context.Context, string, string, int, int) ([]RoleBinding, int, error)
	AssignRole(context.Context, string, string) error
	RemoveRole(context.Context, string, string) error
	ListPermissions(context.Context, string, string, int, int) ([]Permission, int, error)
	GrantPermission(context.Context, string, string, string) error
	RevokePermission(context.Context, string, string, string) error
	ListConfigHistory(context.Context, string, string, string, int, int) ([]History, error)
	PublishConfig(context.Context, Config) error
	DeleteConfig(context.Context, string, string, string) error
	ListServices(context.Context, string, string, string, int, int) ([]Service, int, error)
	CreateService(context.Context, string, string, string, float64, map[string]string) error
	UpdateService(context.Context, string, string, string, float64, map[string]string) error
	DeleteService(context.Context, string, string, string) error
	ListInstances(context.Context, string, string, string, bool) ([]Instance, error)
	RegisterInstance(context.Context, string, string, string, string, int, map[string]string) error
	UpdateInstance(context.Context, string, string, string, string, int, float64, bool, bool, string, map[string]string) error
	DeregisterInstance(context.Context, string, string, string, string, int) error
}

type Dependencies struct {
	ProviderFor func(int64) (Provider, error)
	ProfileName func(int64) string
}
type State struct{ deps Dependencies }

func New(deps Dependencies) *State                { return &State{deps: deps} }
func (s *State) Open(id int64) (*Document, error) { return Open(id, s.deps) }
func (s *State) Close(d *Document) {
	if d != nil {
		d.Close()
	}
}

type result struct {
	namespaces  []Namespace
	configs     []Config
	histories   []History
	services    []Service
	instances   []Instance
	matches     []ContentMatch
	dashboard   Dashboard
	users       []User
	roles       []RoleBinding
	permissions []Permission
	err         error
	status      string
}

type Document struct {
	mu                                                                                                                                                        sync.Mutex
	profileID                                                                                                                                                 int64
	provider                                                                                                                                                  Provider
	name                                                                                                                                                      string
	namespace, namespaceName, dataID, group, content, configType                                                                                              string
	service, instanceIP, instancePort, instanceWeight, instanceEnabled, instanceHealthy, instanceCluster, instanceMetadata, protectThreshold, serviceMetadata string
	status                                                                                                                                                    string
	busy, closed, loaded                                                                                                                                      bool
	batchDeleteConfirm                                                                                                                                        bool
	cancel                                                                                                                                                    context.CancelFunc
	results                                                                                                                                                   chan result
	namespaces                                                                                                                                                []Namespace
	configs                                                                                                                                                   []Config
	histories                                                                                                                                                 []History
	services                                                                                                                                                  []Service
	instances                                                                                                                                                 []Instance
	matches                                                                                                                                                   []ContentMatch
	users                                                                                                                                                     []User
	roles                                                                                                                                                     []RoleBinding
	permissions                                                                                                                                               []Permission
	searchQuery                                                                                                                                               string
	dashboard                                                                                                                                                 Dashboard
	userName, userPassword                                                                                                                                    string
	roleName, permissionResource, permissionAction                                                                                                            string
}

func Open(id int64, deps Dependencies) (*Document, error) {
	if id <= 0 || deps.ProviderFor == nil {
		return nil, fmt.Errorf("invalid Nacos workspace profile")
	}
	p, err := deps.ProviderFor(id)
	if err != nil || p == nil {
		return nil, err
	}
	name := "Nacos 控制台"
	if deps.ProfileName != nil && deps.ProfileName(id) != "" {
		name = deps.ProfileName(id) + " · Nacos"
	}
	return &Document{profileID: id, provider: p, name: name, group: "DEFAULT_GROUP", configType: "text", instanceIP: "127.0.0.1", instancePort: "19999", instanceWeight: "1", instanceEnabled: "true", instanceHealthy: "true", status: "就绪", protectThreshold: "0", results: make(chan result, 4)}, nil
}
func (d *Document) ProfileID() int64 { return d.profileID }
func (d *Document) Name() string     { return d.name }
func (d *Document) Busy() bool       { return d.busy }
func (d *Document) Status() string   { return d.status }
func (d *Document) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.closed = true
	if d.cancel != nil {
		d.cancel()
	}
}
func (d *Document) start(work func(context.Context) result) {
	if d.busy || d.closed {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	go func() {
		r := work(ctx)
		select {
		case d.results <- r:
		case <-ctx.Done():
		}
	}()
}
func (d *Document) createNamespace() {
	if strings.TrimSpace(d.namespace) == "" {
		d.status = "Namespace ID 不能为空"
		return
	}
	id, name, provider := d.namespace, d.namespaceName, d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.CreateNamespace(ctx, id, name, "NyaDB workspace"), status: "命名空间已创建"}
	})
}
func (d *Document) deleteNamespace() {
	if strings.TrimSpace(d.namespace) == "" {
		d.status = "Namespace ID 不能为空"
		return
	}
	id, provider := d.namespace, d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.DeleteNamespace(ctx, id), status: "命名空间已删除"}
	})
}

func (d *Document) updateNamespace() {
	if strings.TrimSpace(d.namespace) == "" || strings.TrimSpace(d.namespaceName) == "" {
		d.status = "Namespace 参数不能为空"
		return
	}
	id, name, provider := d.namespace, d.namespaceName, d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.UpdateNamespace(ctx, id, name, "NyaDB workspace"), status: "命名空间已更新"}
	})
}

func (d *Document) refresh() {
	namespace, dataID, group, service, provider := d.namespace, d.dataID, d.group, d.service, d.provider
	d.start(func(ctx context.Context) result {
		ns, err := provider.Namespaces(ctx)
		if err != nil {
			return result{err: err, status: "刷新失败"}
		}
		configs, _, err := provider.ListConfigs(ctx, namespace, "", 1, 100)
		if err != nil {
			return result{namespaces: ns, err: err, status: "配置刷新失败"}
		}
		var histories []History
		if strings.TrimSpace(dataID) != "" {
			histories, err = provider.ListConfigHistory(ctx, namespace, dataID, group, 1, 100)
			if err != nil {
				return result{namespaces: ns, configs: configs, err: err, status: "历史刷新失败"}
			}
		}
		services, _, err := provider.ListServices(ctx, namespace, group, "", 1, 100)
		if err != nil {
			return result{namespaces: ns, configs: configs, err: err, status: "服务刷新失败"}
		}
		var instances []Instance
		if strings.TrimSpace(service) != "" {
			instances, err = provider.ListInstances(ctx, namespace, group, service, false)
		}
		return result{namespaces: ns, configs: configs, histories: histories, services: services, instances: instances, err: err, status: "已刷新"}
	})
}
func (d *Document) publish() {
	if strings.TrimSpace(d.dataID) == "" {
		d.status = "Data ID 不能为空"
		return
	}
	item := Config{DataID: d.dataID, Group: d.group, Tenant: d.namespace, Content: d.content, Type: d.configType}
	provider := d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.PublishConfig(ctx, item), status: "配置已发布"}
	})
}
func (d *Document) deleteConfig() {
	if strings.TrimSpace(d.dataID) == "" {
		d.status = "Data ID 不能为空"
		return
	}
	tenant, dataID, group, provider := d.namespace, d.dataID, d.group, d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.DeleteConfig(ctx, tenant, dataID, group), status: "配置已删除"}
	})
}

func (d *Document) requestBatchDelete() {
	if len(d.configs) == 0 {
		d.status = "当前配置列表为空"
		return
	}
	d.batchDeleteConfirm = true
	d.status = fmt.Sprintf("将删除当前列表 %d 项配置，请再次确认", len(d.configs))
}

func (d *Document) confirmBatchDelete() {
	if !d.batchDeleteConfirm || d.busy {
		return
	}
	d.batchDeleteConfirm = false
	items, provider := append([]Config(nil), d.configs...), d.provider
	tenant := d.namespace
	d.start(func(ctx context.Context) result {
		deleted, failed := 0, 0
		remaining := make([]Config, 0, len(items))
		for i, item := range items {
			if err := ctx.Err(); err != nil {
				remaining = append(remaining, items[i:]...)
				return result{configs: remaining, err: err}
			}
			if err := provider.DeleteConfig(ctx, tenant, item.DataID, item.Group); err != nil {
				failed++
				remaining = append(remaining, item)
				continue
			}
			deleted++
		}
		return result{configs: remaining, status: fmt.Sprintf("批量删除完成，成功 %d 项，失败 %d 项", deleted, failed)}
	})
}

func (d *Document) searchContent() {
	query, namespace, group, provider := strings.TrimSpace(d.searchQuery), d.namespace, d.group, d.provider
	if query == "" {
		d.status = "内容搜索词不能为空"
		d.matches = nil
		return
	}
	d.start(func(ctx context.Context) result {
		matches, err := provider.SearchConfigContent(ctx, namespace, query, group, 1000)
		return result{matches: matches, err: err, status: fmt.Sprintf("内容搜索完成，匹配 %d 项", len(matches))}
	})
}

func (d *Document) refreshDashboard() {
	namespace, provider := d.namespace, d.provider
	d.start(func(ctx context.Context) result {
		dashboard, err := provider.Dashboard(ctx, namespace)
		return result{dashboard: dashboard, err: err, status: "仪表盘已刷新"}
	})
}

func (d *Document) refreshUsers() {
	provider := d.provider
	d.start(func(ctx context.Context) result {
		users, _, err := provider.ListUsers(ctx, "", 1, 500)
		return result{users: users, err: err, status: "用户已刷新"}
	})
}
func (d *Document) createUser() {
	username, password, provider := strings.TrimSpace(d.userName), d.userPassword, d.provider
	if username == "" || len([]rune(password)) < 6 {
		d.status = "用户参数无效"
		return
	}
	d.start(func(ctx context.Context) result {
		return result{err: provider.CreateUser(ctx, username, password), status: "用户已创建"}
	})
}
func (d *Document) updateUserPassword() {
	username, password, provider := strings.TrimSpace(d.userName), d.userPassword, d.provider
	if username == "" || len([]rune(password)) < 6 {
		d.status = "用户参数无效"
		return
	}
	d.start(func(ctx context.Context) result {
		return result{err: provider.UpdateUserPassword(ctx, username, password), status: "用户密码已更新"}
	})
}
func (d *Document) deleteUser() {
	username, provider := strings.TrimSpace(d.userName), d.provider
	if username == "" {
		d.status = "用户名不能为空"
		return
	}
	d.start(func(ctx context.Context) result {
		return result{err: provider.DeleteUser(ctx, username), status: "用户已删除"}
	})
}
func (d *Document) refreshRoles() {
	provider := d.provider
	d.start(func(ctx context.Context) result {
		roles, _, err := provider.ListRoles(ctx, d.userName, d.roleName, 1, 500)
		return result{roles: roles, err: err, status: "角色已刷新"}
	})
}
func (d *Document) assignRole(remove bool) {
	username, role, provider := strings.TrimSpace(d.userName), strings.TrimSpace(d.roleName), d.provider
	if username == "" || role == "" {
		d.status = "角色参数无效"
		return
	}
	d.start(func(ctx context.Context) result {
		var err error
		status := "角色已绑定"
		if remove {
			err = provider.RemoveRole(ctx, username, role)
			status = "角色绑定已删除"
		} else {
			err = provider.AssignRole(ctx, username, role)
		}
		return result{err: err, status: status}
	})
}
func (d *Document) refreshPermissions() {
	provider := d.provider
	d.start(func(ctx context.Context) result {
		permissions, _, err := provider.ListPermissions(ctx, d.roleName, d.permissionResource, 1, 500)
		return result{permissions: permissions, err: err, status: "权限已刷新"}
	})
}
func (d *Document) grantPermission(revoke bool) {
	role, resource, action, provider := strings.TrimSpace(d.roleName), strings.TrimSpace(d.permissionResource), strings.TrimSpace(d.permissionAction), d.provider
	if role == "" || resource == "" || (action != "r" && action != "w" && action != "rw") {
		d.status = "权限参数无效"
		return
	}
	d.start(func(ctx context.Context) result {
		var err error
		status := "权限已授予"
		if revoke {
			err = provider.RevokePermission(ctx, role, resource, action)
			status = "权限已撤销"
		} else {
			err = provider.GrantPermission(ctx, role, resource, action)
		}
		return result{err: err, status: status}
	})
}

func (d *Document) serviceThreshold() (float64, bool) {
	value, err := strconv.ParseFloat(strings.TrimSpace(d.protectThreshold), 64)
	return value, err == nil && value >= 0 && value <= 1
}
func (d *Document) serviceMetadataValue() (map[string]string, bool) {
	return parseMetadata(d.serviceMetadata)
}
func parseMetadata(raw string) (map[string]string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, true
	}
	var metadata map[string]string
	if json.Unmarshal([]byte(raw), &metadata) != nil {
		return nil, false
	}
	return metadata, true
}
func (d *Document) createService() {
	threshold, ok := d.serviceThreshold()
	metadata, metadataOK := d.serviceMetadataValue()
	if strings.TrimSpace(d.service) == "" || !ok || !metadataOK {
		d.status = "Service 参数无效"
		return
	}
	service, group, tenant, provider := d.service, d.group, d.namespace, d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.CreateService(ctx, tenant, group, service, threshold, metadata), status: "服务已创建"}
	})
}
func (d *Document) updateService() {
	threshold, ok := d.serviceThreshold()
	metadata, metadataOK := d.serviceMetadataValue()
	if strings.TrimSpace(d.service) == "" || !ok || !metadataOK {
		d.status = "Service 参数无效"
		return
	}
	service, group, tenant, provider := d.service, d.group, d.namespace, d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.UpdateService(ctx, tenant, group, service, threshold, metadata), status: "服务已更新"}
	})
}
func (d *Document) deleteService() {
	if strings.TrimSpace(d.service) == "" {
		d.status = "Service name 不能为空"
		return
	}
	service, group, tenant, provider := d.service, d.group, d.namespace, d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.DeleteService(ctx, tenant, group, service), status: "服务已删除"}
	})
}
func (d *Document) register() {
	port, err := strconv.Atoi(strings.TrimSpace(d.instancePort))
	metadata, metadataOK := parseMetadata(d.instanceMetadata)
	if err != nil || port < 1 || port > 65535 || strings.TrimSpace(d.service) == "" || strings.TrimSpace(d.instanceIP) == "" || !metadataOK {
		d.status = "实例参数无效"
		return
	}
	service, ip, group, ns, provider := d.service, d.instanceIP, d.group, d.namespace, d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.RegisterInstance(ctx, ns, group, service, ip, port, metadata), status: "实例已注册"}
	})
}
func (d *Document) updateInstance() {
	port, portErr := strconv.Atoi(strings.TrimSpace(d.instancePort))
	weight, weightErr := strconv.ParseFloat(strings.TrimSpace(d.instanceWeight), 64)
	enabled, enabledErr := strconv.ParseBool(strings.TrimSpace(d.instanceEnabled))
	healthy, healthyErr := strconv.ParseBool(strings.TrimSpace(d.instanceHealthy))
	metadata, metadataOK := parseMetadata(d.instanceMetadata)
	if portErr != nil || port < 1 || port > 65535 || weightErr != nil || weight < 0 || enabledErr != nil || healthyErr != nil || !metadataOK || strings.TrimSpace(d.service) == "" || strings.TrimSpace(d.instanceIP) == "" {
		d.status = "实例参数无效"
		return
	}
	service, ip, group, ns, cluster, provider := d.service, d.instanceIP, d.group, d.namespace, d.instanceCluster, d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.UpdateInstance(ctx, ns, group, service, ip, port, weight, enabled, healthy, cluster, metadata), status: "实例已更新"}
	})
}
func (d *Document) deregister() {
	port, err := strconv.Atoi(strings.TrimSpace(d.instancePort))
	if err != nil || port < 1 || port > 65535 || strings.TrimSpace(d.service) == "" || strings.TrimSpace(d.instanceIP) == "" {
		d.status = "实例参数无效"
		return
	}
	service, ip, group, ns, provider := d.service, d.instanceIP, d.group, d.namespace, d.provider
	d.start(func(ctx context.Context) result {
		return result{err: provider.DeregisterInstance(ctx, ns, group, service, ip, port), status: "实例已注销"}
	})
}
func (d *Document) consume() {
	for {
		select {
		case r := <-d.results:
			d.busy = false
			d.cancel = nil
			if r.namespaces != nil {
				d.namespaces = r.namespaces
			}
			if r.configs != nil {
				d.configs = r.configs
			}
			if r.histories != nil {
				d.histories = r.histories
			}
			if r.services != nil {
				d.services = r.services
			}
			if r.instances != nil {
				d.instances = r.instances
			}
			if r.matches != nil {
				d.matches = r.matches
			}
			if r.dashboard.Status != "" {
				d.dashboard = r.dashboard
			}
			if r.users != nil {
				d.users = r.users
			}
			if r.roles != nil {
				d.roles = r.roles
			}
			if r.permissions != nil {
				d.permissions = r.permissions
			}
			if r.err != nil {
				d.status = r.err.Error()
			} else {
				d.status = r.status
				d.loaded = true
			}
		default:
			return
		}
	}
}
func (d *Document) View(c *ui.Context) {
	d.consume()
	if !d.busy && !d.loaded {
		d.refresh()
	}
	p := theme.Colors(c)
	ui.Column(c).Fill().Padding(12, 14).Gap(8).Background(p.Panel).Children(func() {
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "命名空间").Width(theme.Font(c, 70))
			ui.TextInput(c, &d.namespace).Label("Namespace ID").Width(theme.Font(c, 180))
			ui.TextInput(c, &d.namespaceName).Label("名称").Grow(1)
			if ui.Button(c, "创建命名空间").Disabled(d.busy).Clicked() {
				d.createNamespace()
			}
			if ui.Button(c, "更新命名空间").Disabled(d.busy).Clicked() {
				d.updateNamespace()
			}
			if ui.Button(c, "删除命名空间").Disabled(d.busy).Clicked() {
				d.deleteNamespace()
			}
			if ui.Button(c, "刷新").Disabled(d.busy).Clicked() {
				d.refresh()
			}
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "配置").Width(theme.Font(c, 70))
			ui.TextInput(c, &d.dataID).Label("Data ID").Width(theme.Font(c, 180))
			ui.TextInput(c, &d.group).Label("Group").Width(theme.Font(c, 150))
			ui.TextInput(c, &d.configType).Label("Type").Width(theme.Font(c, 100))
			ui.TextInput(c, &d.content).Label("Content").Grow(1)
			if ui.Button(c, "发布配置").Disabled(d.busy).Clicked() {
				d.publish()
			}
			if ui.Button(c, "删除配置").Disabled(d.busy).Clicked() {
				d.deleteConfig()
			}
			if d.batchDeleteConfirm {
				if ui.Button(c, "确认批量删除").Disabled(d.busy).Clicked() {
					d.confirmBatchDelete()
				}
			} else if ui.Button(c, "批量删除当前列表").Disabled(d.busy).Clicked() {
				d.requestBatchDelete()
			}
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "仪表盘").Width(theme.Font(c, 70))
			if ui.Button(c, "刷新仪表盘").Disabled(d.busy).Clicked() {
				d.refreshDashboard()
			}
			if d.dashboard.Status != "" {
				ui.Text(c, fmt.Sprintf("状态 %s · 命名空间 %d · 配置 %d · 服务 %d", d.dashboard.Status, d.dashboard.NamespaceCount, d.dashboard.ConfigCount, d.dashboard.ServiceCount)).TextColor(p.Muted)
			}
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "用户").Width(theme.Font(c, 70))
			ui.TextInput(c, &d.userName).Label("用户名").Width(theme.Font(c, 160))
			ui.TextInput(c, &d.userPassword).Label("密码").Width(theme.Font(c, 160))
			if ui.Button(c, "刷新用户").Disabled(d.busy).Clicked() {
				d.refreshUsers()
			}
			if ui.Button(c, "创建用户").Disabled(d.busy).Clicked() {
				d.createUser()
			}
			if ui.Button(c, "更新用户密码").Disabled(d.busy).Clicked() {
				d.updateUserPassword()
			}
			if ui.Button(c, "删除用户").Disabled(d.busy).Clicked() {
				d.deleteUser()
			}
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "角色").Width(theme.Font(c, 70))
			ui.TextInput(c, &d.roleName).Label("Role name").Width(theme.Font(c, 160))
			if ui.Button(c, "刷新角色").Disabled(d.busy).Clicked() {
				d.refreshRoles()
			}
			if ui.Button(c, "绑定角色").Disabled(d.busy).Clicked() {
				d.assignRole(false)
			}
			if ui.Button(c, "删除角色绑定").Disabled(d.busy).Clicked() {
				d.assignRole(true)
			}
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "权限").Width(theme.Font(c, 70))
			ui.TextInput(c, &d.permissionResource).Label("资源").Width(theme.Font(c, 180))
			ui.TextInput(c, &d.permissionAction).Label("动作 r/w/rw").Width(theme.Font(c, 120))
			if ui.Button(c, "刷新权限").Disabled(d.busy).Clicked() {
				d.refreshPermissions()
			}
			if ui.Button(c, "授予权限").Disabled(d.busy).Clicked() {
				d.grantPermission(false)
			}
			if ui.Button(c, "撤销权限").Disabled(d.busy).Clicked() {
				d.grantPermission(true)
			}
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "内容搜索").Width(theme.Font(c, 70))
			ui.TextInput(c, &d.searchQuery).Label("正文关键词").Grow(1)
			if ui.Button(c, "搜索配置正文").Disabled(d.busy).Clicked() {
				d.searchContent()
			}
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "服务").Width(theme.Font(c, 70))
			ui.TextInput(c, &d.service).Label("Service name").Grow(1)
			ui.TextInput(c, &d.protectThreshold).Label("保护阈值").Width(theme.Font(c, 100))
			ui.TextInput(c, &d.serviceMetadata).Label("Metadata JSON").Width(theme.Font(c, 180))
			if ui.Button(c, "创建服务").Disabled(d.busy).Clicked() {
				d.createService()
			}
			if ui.Button(c, "更新服务").Disabled(d.busy).Clicked() {
				d.updateService()
			}
			if ui.Button(c, "删除服务").Disabled(d.busy).Clicked() {
				d.deleteService()
			}
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "实例").Width(theme.Font(c, 70))
			ui.TextInput(c, &d.instanceIP).Label("IP").Width(theme.Font(c, 130))
			ui.TextInput(c, &d.instancePort).Label("Port").Width(theme.Font(c, 90))
			ui.TextInput(c, &d.instanceWeight).Label("权重").Width(theme.Font(c, 70))
			ui.TextInput(c, &d.instanceEnabled).Label("Enabled").Width(theme.Font(c, 90))
			ui.TextInput(c, &d.instanceHealthy).Label("Healthy").Width(theme.Font(c, 90))
			ui.TextInput(c, &d.instanceCluster).Label("Cluster").Width(theme.Font(c, 100))
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "实例属性").Width(theme.Font(c, 70))
			ui.TextInput(c, &d.instanceMetadata).Label("Instance Metadata").Width(theme.Font(c, 180))
			if ui.Button(c, "注册实例").Disabled(d.busy).Clicked() {
				d.register()
			}
			if ui.Button(c, "更新实例").Disabled(d.busy).Clicked() {
				d.updateInstance()
			}
			if ui.Button(c, "注销实例").Disabled(d.busy).Clicked() {
				d.deregister()
			}
		})
		ui.Row(c).Gap(6).Children(func() { ui.Text(c, d.status).TextColor(p.Muted) })
		ui.Text(c, fmt.Sprintf("命名空间 %d · 配置 %d · 历史 %d · 服务 %d · 实例 %d", len(d.namespaces), len(d.configs), len(d.histories), len(d.services), len(d.instances))).TextColor(p.Muted)
		for _, n := range d.namespaces {
			ui.Text(c, fmt.Sprintf("Namespace %s · %s", n.ID, n.Name)).SingleLine()
		}
		for _, item := range d.configs {
			ui.Text(c, fmt.Sprintf("配置 %s · %s · %s", item.DataID, item.Group, item.Type)).SingleLine()
		}
		for _, history := range d.histories {
			ui.Text(c, fmt.Sprintf("历史 %s · %s", history.ID, history.Type)).SingleLine()
		}
		for _, match := range d.matches {
			ui.Text(c, fmt.Sprintf("正文匹配 %s · %s · 第 %d 行 · %s", match.DataID, match.Group, match.Line, match.Snippet)).SingleLine()
		}
		for _, user := range d.users {
			ui.Text(c, fmt.Sprintf("用户 %s", user.Username)).SingleLine()
		}
		for _, role := range d.roles {
			ui.Text(c, fmt.Sprintf("角色 %s · %s", role.Role, role.Username)).SingleLine()
		}
		for _, permission := range d.permissions {
			ui.Text(c, fmt.Sprintf("权限 %s · %s · %s", permission.Role, permission.Resource, permission.Action)).SingleLine()
		}
		for _, svc := range d.services {
			metadata, _ := json.Marshal(svc.Metadata)
			ui.Text(c, fmt.Sprintf("服务 %s · %s · 保护阈值 %.2f · Metadata %s", svc.Name, svc.Group, svc.ProtectThreshold, string(metadata))).SingleLine()
		}
		for _, ins := range d.instances {
			ui.Text(c, fmt.Sprintf("实例 %s:%d · 权重 %.2f · 健康 %t · 启用 %t", ins.IP, ins.Port, ins.Weight, ins.Healthy, ins.Enabled)).SingleLine()
		}
	})
}
