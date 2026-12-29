package shell

import (
	"context"
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	nacossvc "github.com/nyakang/nyadb/internal/services/nacos"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestNacosPublicConnectionUIAndExplicitRecoveryFixture(t *testing.T) {
	if os.Getenv("NYADB_NACOS_SHELL_IT") != "1" {
		t.Skip("requires explicit disposable Nacos server")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_NACOS_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_NACOS_PORT required")
	}
	s, tt, service, _ := profileTestState(t)
	s.runtime.Register(connections.Nacos, dbruntime.ProviderFunc(func(ctx context.Context, p connections.Profile, secret string) (contract.Session, error) {
		return nacossvc.OpenSession(ctx, p, secret)
	}))
	p, _ := connections.Defaults(connections.Nacos)
	p.Name = "Nacos live"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	p, err = service.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	s.loadProfiles()
	s.selectProfileByName(p.Name)
	s.startMySQLSession(ui.Services{})
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && s.sessions.StatusFor(p.ID) == "连接中" {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if status := s.sessions.StatusFor(p.ID); status != "已连接" {
		t.Fatalf("Nacos UI connection failed: %s", s.sessions.Current().Error)
	}
	if s.sessions.Current().Kind != connections.Nacos {
		t.Fatal("UI lost Nacos identity")
	}
	if !s.OpenNacosConsole(p.ID) || s.currentTab().kind != tabNacos {
		t.Fatal("Nacos admin console did not open")
	}
	for i := 0; i < 400; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("配置") && tt.HasText("发布配置") {
			break
		}
	}
	for _, label := range []string{"命名空间", "Namespace ID", "创建命名空间", "更新命名空间", "删除命名空间", "Data ID", "发布配置", "删除配置", "内容搜索", "正文关键词", "搜索配置正文", "刷新仪表盘", "仪表盘", "用户", "用户名", "密码", "刷新用户", "创建用户", "更新用户密码", "删除用户", "角色", "Role name", "刷新角色", "绑定角色", "删除角色绑定", "权限", "资源", "动作 r/w/rw", "刷新权限", "授予权限", "撤销权限", "服务", "Metadata JSON", "Instance Metadata", "权重", "Enabled", "Healthy", "Cluster", "创建服务", "更新服务", "删除服务", "注册实例", "更新实例", "注销实例"} {
		if !tt.HasText(label) {
			t.Fatalf("Nacos console missing %q", label)
		}
	}
	namespaceID := fmt.Sprintf("nyadb-ui-ns-%d", time.Now().UnixNano())
	setTestInput(t, tt, "Namespace ID", namespaceID)
	setTestInput(t, tt, "名称", "NyaDB UI namespace")
	if err := tt.Click("创建命名空间"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("命名空间已创建"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("命名空间已创建") {
		t.Fatalf("Nacos namespace creation failed: %s", s.currentTab().nacos.Status())
	}
	setTestInput(t, tt, "名称", "NyaDB UI namespace renamed")
	if err := tt.Click("更新命名空间"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("命名空间已更新"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("命名空间已更新") {
		t.Fatalf("Nacos namespace update failed: %s", s.currentTab().nacos.Status())
	}
	if err := tt.Click("刷新"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("Namespace "+namespaceID); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("Namespace " + namespaceID) {
		t.Fatal("Nacos console did not show created namespace")
	}
	if !tt.HasText("NyaDB UI namespace renamed") {
		t.Fatal("Nacos console did not show updated namespace")
	}
	dataID := fmt.Sprintf("nyadb-ui-%d", time.Now().UnixNano())
	serviceName := fmt.Sprintf("nyadb-ui-service-%d", time.Now().UnixNano())
	userName := fmt.Sprintf("nyadb-ui-user-%d", time.Now().UnixNano())
	setTestInput(t, tt, "Data ID", dataID)
	setTestInput(t, tt, "Content", "ui: verified")
	if err := tt.Click("发布配置"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("配置已发布"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("配置已发布") {
		t.Fatalf("Nacos config publish failed: %s", s.currentTab().nacos.Status())
	}
	if err := tt.Click("刷新仪表盘"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("状态 UP"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("状态 UP") || !tt.HasText("配置 1") {
		t.Fatalf("Nacos dashboard failed: %s", s.currentTab().nacos.Status())
	}
	batchDataID := fmt.Sprintf("nyadb-ui-batch-%d", time.Now().UnixNano())
	setTestInput(t, tt, "Data ID", batchDataID)
	setTestInput(t, tt, "Content", "batch: verified")
	if err := tt.Click("发布配置"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("配置已发布"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("配置已发布") {
		t.Fatalf("Nacos batch fixture config publish failed: %s", s.currentTab().nacos.Status())
	}
	setTestInput(t, tt, "用户名", userName)
	setTestInput(t, tt, "密码", "Secret123!")
	if err := tt.Click("创建用户"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("用户已创建"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("用户已创建") {
		t.Fatalf("Nacos user creation failed: %s", s.currentTab().nacos.Status())
	}
	setTestInput(t, tt, "密码", "Secret456!")
	if err := tt.Click("更新用户密码"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("用户密码已更新"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("用户密码已更新") {
		t.Fatalf("Nacos user password update failed: %s", s.currentTab().nacos.Status())
	}
	setTestInput(t, tt, "Role name", "nyadb-ui-role")
	if err := tt.Click("绑定角色"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("角色已绑定"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("角色已绑定") {
		t.Fatalf("Nacos role assignment failed: %s", s.currentTab().nacos.Status())
	}
	setTestInput(t, tt, "资源", "nyadb-ui:*:*")
	setTestInput(t, tt, "动作 r/w/rw", "rw")
	if err := tt.Click("授予权限"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("权限已授予"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("权限已授予") {
		t.Fatalf("Nacos permission grant failed: %s", s.currentTab().nacos.Status())
	}
	if err := tt.Click("刷新角色"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("角色 nyadb-ui-role"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("角色 nyadb-ui-role") {
		t.Fatal("Nacos console did not show role binding")
	}
	if err := tt.Click("刷新权限"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("权限 nyadb-ui-role"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("权限 nyadb-ui-role") {
		t.Fatal("Nacos console did not show permission")
	}
	if err := tt.Click("撤销权限"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("权限已撤销"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("权限已撤销") {
		t.Fatalf("Nacos permission revoke failed: %s", s.currentTab().nacos.Status())
	}
	if err := tt.Click("删除角色绑定"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("角色绑定已删除"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("角色绑定已删除") {
		t.Fatalf("Nacos role removal failed: %s", s.currentTab().nacos.Status())
	}
	if err := tt.Click("刷新用户"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("用户 "+userName); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("用户 " + userName) {
		t.Fatal("Nacos console did not show created user")
	}
	if err := tt.Click("删除用户"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("用户已删除"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("用户已删除") {
		t.Fatalf("Nacos user deletion failed: %s", s.currentTab().nacos.Status())
	}
	setTestInput(t, tt, "正文关键词", "verified")
	if err := tt.Click("搜索配置正文"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("内容搜索完成"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("内容搜索完成") || !tt.HasText("正文匹配 "+dataID) {
		t.Fatalf("Nacos content search failed: %s", s.currentTab().nacos.Status())
	}
	if err := tt.Click("刷新"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("历史 0"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("历史 0") {
		t.Fatalf("Nacos console did not display config history: %s", s.currentTab().nacos.Status())
	}
	setTestInput(t, tt, "Service name", serviceName)
	setTestInput(t, tt, "IP", "127.0.0.1")
	setTestInput(t, tt, "Port", "19997")
	setTestInput(t, tt, "Metadata JSON", `{"owner":"nyadb-ui"}`)
	setTestInput(t, tt, "Instance Metadata", `{"zone":"blue"}`)
	if err := tt.Click("创建服务"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("服务已创建"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("服务已创建") {
		t.Fatalf("Nacos service creation failed: %s", s.currentTab().nacos.Status())
	}
	setTestInput(t, tt, "保护阈值", "0.3")
	setTestInput(t, tt, "Metadata JSON", `{"owner":"nyadb-ui-updated"}`)
	if err := tt.Click("更新服务"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("服务已更新"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("服务已更新") {
		t.Fatalf("Nacos service update failed: %s", s.currentTab().nacos.Status())
	}
	if err := tt.Click("注册实例"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("实例已注册"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("实例已注册") {
		t.Fatalf("Nacos instance registration failed: %s", s.currentTab().nacos.Status())
	}
	setTestInput(t, tt, "权重", "0.5")
	setTestInput(t, tt, "Cluster", "blue")
	setTestInput(t, tt, "Instance Metadata", `{"zone":"updated"}`)
	if err := tt.Click("更新实例"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("实例已更新"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("实例已更新") {
		t.Fatalf("Nacos instance update failed: %s", s.currentTab().nacos.Status())
	}
	if err := tt.Click("刷新"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("实例 127.0.0.1:19997"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("实例 127.0.0.1:19997") {
		t.Fatal("Nacos console did not show registered instance")
	}
	if !tt.HasText(`Metadata {"owner":"nyadb-ui-updated"}`) {
		t.Fatal("Nacos console did not show service metadata from the live definition")
	}
	if err := tt.Click("注销实例"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("实例已注销"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("实例已注销") {
		t.Fatalf("Nacos instance deregistration failed: %s", s.currentTab().nacos.Status())
	}
	for i := 0; i < 100; i++ {
		tt.Frame()
		if !s.currentTab().nacos.Busy() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := tt.Click("删除服务"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("服务已删除"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("服务已删除") {
		t.Fatalf("Nacos service deletion failed: %s", s.currentTab().nacos.Status())
	}
	if err := tt.Click("刷新"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("配置 2"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("配置 2") {
		t.Fatalf("Nacos batch fixture configs did not refresh: %s", s.currentTab().nacos.Status())
	}
	if err := tt.Click("批量删除当前列表"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("请再次确认") {
		t.Fatal("Nacos batch delete did not require confirmation")
	}
	if err := tt.Click("确认批量删除"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("批量删除完成，成功 2 项"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("批量删除完成，成功 2 项") {
		t.Fatalf("Nacos batch config deletion failed: %s", s.currentTab().nacos.Status())
	}
	for i := 0; i < 100; i++ {
		tt.Frame()
		if !s.currentTab().nacos.Busy() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := tt.Click("删除命名空间"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && !tt.HasText("命名空间已删除"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("命名空间已删除") {
		t.Fatalf("Nacos namespace deletion failed: %s", s.currentTab().nacos.Status())
	}
	s.disconnectMySQLProfile(p.ID)
	if s.sessions.StatusFor(p.ID) == "已连接" {
		t.Fatal("Nacos disconnect did not settle")
	}
}
