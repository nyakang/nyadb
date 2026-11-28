package connectioneditor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
)

func agentDiscoveryEditor(t *testing.T) (*testEditor, *ui.Tester) {
	t.Helper()
	s, _ := mysqlSSHTester(t)
	s.connectionDraft.MySQLAdvanced.SSH.Enabled = true
	s.connectionDraft.MySQLAdvanced.SSH.AuthMethod = connections.MySQLSSHAgent
	s.connectionDraft.MySQLAdvanced.SSH.AgentSocket = "original.sock"
	s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint = "manual-original"
	s.resolveSSHAgentSocket = func(socket string) string { return "captured/" + socket }
	return s, ui.NewTester(s.ConnectionWindowView, 900, 700)
}
func settleAgentDiscovery(t *testing.T, s *testEditor, tt *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for s.sshAgentDiscovery.results != nil && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(time.Millisecond)
	}
	if s.sshAgentDiscovery.results != nil {
		t.Fatal("original discovery never settled")
	}
}
func TestSSHAgentDiscoveryOriginalCaptureExplicitSelectionAndRefresh(t *testing.T) {
	s, tt := agentDiscoveryEditor(t)
	s.listSSHAgentIdentities = func(_ context.Context, socket string) ([]connections.SSHAgentIdentity, error) {
		if socket != "captured/original.sock" {
			return nil, errors.New("request socket changed")
		}
		return []connections.SSHAgentIdentity{{Fingerprint: "SHA256:one", Algorithm: "ssh-ed25519", Comment: "first"}, {Fingerprint: "SHA256:two", Algorithm: "ssh-ed25519", Comment: "second"}}, nil
	}
	tt.Frame()
	if err := tt.Click("读取 Agent 密钥"); err != nil {
		t.Fatal(err)
	}
	settleAgentDiscovery(t, s, tt)
	if s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint != "manual-original" || len(s.sshAgentDiscovery.identities) != 2 {
		t.Fatal("list auto-selected or lost identities")
	}
	if err := tt.Click("选择 Agent 密钥 2"); err != nil {
		t.Fatal(err)
	}
	if s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint != "SHA256:two" {
		t.Fatal("explicit selection failed")
	}
	if err := tt.Click("依次尝试所有密钥"); err != nil {
		t.Fatal(err)
	}
	if s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint != "" {
		t.Fatal("all-key selection did not clear only fingerprint")
	}
	s.listSSHAgentIdentities = func(context.Context, string) ([]connections.SSHAgentIdentity, error) { return nil, nil }
	if err := tt.Click("读取 Agent 密钥"); err != nil {
		t.Fatal(err)
	}
	settleAgentDiscovery(t, s, tt)
	if !tt.HasText("Agent 未返回密钥；请解锁或添加密钥后重新读取") || len(s.sshAgentDiscovery.identities) != 0 {
		t.Fatal("refresh retained removed identities")
	}
}
func TestSSHAgentDiscoveryCancelWaitsForOriginalAcknowledgement(t *testing.T) {
	s, tt := agentDiscoveryEditor(t)
	entered := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	s.listSSHAgentIdentities = func(ctx context.Context, _ string) ([]connections.SSHAgentIdentity, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return []connections.SSHAgentIdentity{{Fingerprint: "late"}}, nil
	}
	tt.Frame()
	if err := tt.Click("读取 Agent 密钥"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("list not started")
	}
	if err := tt.Click("取消读取"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("original not canceled")
	}
	tt.Frame()
	if s.sshAgentDiscovery.results == nil || !s.sshAgentDiscovery.canceling || !tt.HasText("正在取消读取…") {
		t.Fatal("cancel settled without executor acknowledgement")
	}
	close(release)
	settleAgentDiscovery(t, s, tt)
	if len(s.sshAgentDiscovery.identities) != 0 || s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint != "manual-original" || !tt.HasText("Agent 密钥读取已取消") {
		t.Fatal("canceled result published")
	}
}
func TestSSHAgentDiscoveryStaleSocketMethodAndEditorCannotPublish(t *testing.T) {
	for _, change := range []string{"socket", "method", "disabled", "reopened"} {
		t.Run(change, func(t *testing.T) {
			s, tt := agentDiscoveryEditor(t)
			entered := make(chan struct{})
			release := make(chan struct{})
			ended := make(chan struct{})
			s.listSSHAgentIdentities = func(ctx context.Context, _ string) ([]connections.SSHAgentIdentity, error) {
				close(entered)
				<-release
				close(ended)
				return []connections.SSHAgentIdentity{{Fingerprint: "stale-original"}}, nil
			}
			tt.Frame()
			if err := tt.Click("读取 Agent 密钥"); err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-time.After(time.Second):
				t.Fatal("list not started")
			}
			switch change {
			case "socket":
				s.connectionDraft.MySQLAdvanced.SSH.AgentSocket = "changed.sock"
			case "method":
				s.connectionDraft.MySQLAdvanced.SSH.AuthMethod = connections.MySQLSSHNone
			case "disabled":
				s.connectionDraft.MySQLAdvanced.SSH.Enabled = false
			case "reopened":
				s.Close()
				if err := s.OpenNew(connections.MySQL, ""); err != nil {
					t.Fatal(err)
				}
				s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint = "new-editor"
			}
			tt.Frame()
			close(release)
			<-ended
			tt.Frame()
			if s.sshAgentDiscovery.results != nil || len(s.sshAgentDiscovery.identities) != 0 || s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint == "stale-original" {
				t.Fatal("stale result reached replacement form")
			}
		})
	}
}

func TestSSHAgentDiscoveryErrorPreservesManualSelectionAndExplicitRetry(t *testing.T) {
	s, tt := agentDiscoveryEditor(t)
	s.listSSHAgentIdentities = func(context.Context, string) ([]connections.SSHAgentIdentity, error) {
		return nil, errors.New("socket unavailable")
	}
	tt.Frame()
	if err := tt.Click("读取 Agent 密钥"); err != nil {
		t.Fatal(err)
	}
	settleAgentDiscovery(t, s, tt)
	if !tt.HasText("读取 Agent 密钥失败，请检查套接字后重试") || s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint != "manual-original" {
		t.Fatal("failure changed original selection")
	}
	s.listSSHAgentIdentities = func(context.Context, string) ([]connections.SSHAgentIdentity, error) {
		return []connections.SSHAgentIdentity{{Fingerprint: "retry", Algorithm: "ssh-ed25519"}}, nil
	}
	if err := tt.Click("读取 Agent 密钥"); err != nil {
		t.Fatal(err)
	}
	settleAgentDiscovery(t, s, tt)
	if len(s.sshAgentDiscovery.identities) != 1 || s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint != "manual-original" {
		t.Fatal("retry auto-selected")
	}
}

func TestSSHAgentDiscoveryAlternativeConfigurationRevokesOriginalList(t *testing.T) {
	s, tt, service, id := editMySQLProfileTester(t)
	profile, err := service.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	profile.MySQLAdvanced.SSH = connections.SSHOptions{Enabled: true, Host: "original", Port: 22, Username: "fixture", AuthMethod: connections.MySQLSSHAgent, AgentSocket: "same.sock", AgentFingerprint: "main-original"}
	s.OpenProfile(profile)
	s.connectionEditorTab = 4
	s.resolveSSHAgentSocket = func(v string) string { return v }
	original := s.currentConnectionSnapshot()
	alternative := original
	alternative.name = "alternative"
	alternative.profile.MySQLAdvanced.SSH.AgentFingerprint = "alternative-original"
	s.connectionOtherConfigs = []connectionEditorSnapshot{alternative}
	entered := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	s.listSSHAgentIdentities = func(ctx context.Context, _ string) ([]connections.SSHAgentIdentity, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return []connections.SSHAgentIdentity{{Fingerprint: "stale"}}, nil
	}
	tt.Frame()
	if err = tt.Click("读取 Agent 密钥"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("original not started")
	}
	s.selectConnectionConfiguration(1)
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("configuration switch did not cancel original")
	}
	close(release)
	tt.Frame()
	if s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint != "alternative-original" || len(s.sshAgentDiscovery.identities) != 0 || s.sshAgentDiscovery.results != nil {
		t.Fatal("original list reached alternative with same socket")
	}
	s.selectConnectionConfiguration(0)
	tt.Frame()
	if s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint != "main-original" {
		t.Fatal("main original fingerprint changed")
	}
}
