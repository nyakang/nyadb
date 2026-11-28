package connectioneditor

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

type sshAgentDiscoveryResult struct {
	identities []connections.SSHAgentIdentity
	err        error
}
type sshAgentDiscovery struct {
	version    uint64
	socket     string
	resolved   string
	results    <-chan sshAgentDiscoveryResult
	cancel     context.CancelFunc
	canceling  bool
	loaded     bool
	identities []connections.SSHAgentIdentity
	message    string
}

func (s *State) sshAgentDiscoveryCurrent() bool {
	a := s.connectionDraft.MySQLAdvanced.SSH
	return s.active && s.connectionDraft.Kind.IsMySQLFamily() && a.Enabled && a.AuthMethod == connections.MySQLSSHAgent && s.sshAgentDiscovery.version == s.mysqlSSHSessionVersion && s.sshAgentDiscovery.socket == a.AgentSocket
}
func (s *State) revokeSSHAgentDiscovery() {
	if s.sshAgentDiscovery.cancel != nil {
		s.sshAgentDiscovery.cancel()
	}
	s.sshAgentDiscovery = sshAgentDiscovery{}
}
func (s *State) reconcileSSHAgentDiscovery() {
	if !s.sshAgentDiscoveryCurrent() {
		s.revokeSSHAgentDiscovery()
	}
}
func (s *State) startSSHAgentDiscovery(services ui.Services) {
	a := s.connectionDraft.MySQLAdvanced.SSH
	s.reconcileSSHAgentDiscovery()
	if !s.active || !s.connectionDraft.Kind.IsMySQLFamily() || !a.Enabled || a.AuthMethod != connections.MySQLSSHAgent || s.sshAgentDiscovery.results != nil || s.listSSHAgentIdentities == nil || s.resolveSSHAgentSocket == nil {
		return
	}
	s.revokeSSHAgentDiscovery()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	results := make(chan sshAgentDiscoveryResult, 1)
	socket := s.resolveSSHAgentSocket(a.AgentSocket)
	s.sshAgentDiscovery = sshAgentDiscovery{version: s.mysqlSSHSessionVersion, socket: a.AgentSocket, resolved: socket, results: results, cancel: cancel}
	list := s.listSSHAgentIdentities
	go func() {
		identities, err := list(ctx, socket)
		if ctx.Err() != nil {
			identities = nil
			err = ctx.Err()
		}
		cancel()
		results <- sshAgentDiscoveryResult{identities: append([]connections.SSHAgentIdentity(nil), identities...), err: err}
		services.Invalidate()
	}()
}
func (s *State) cancelSSHAgentDiscovery() {
	if s.sshAgentDiscovery.results != nil && !s.sshAgentDiscovery.canceling {
		s.sshAgentDiscovery.canceling = true
		s.sshAgentDiscovery.cancel()
	}
}
func (s *State) consumeSSHAgentDiscovery() {
	s.reconcileSSHAgentDiscovery()
	w := &s.sshAgentDiscovery
	if w.results == nil {
		return
	}
	select {
	case result := <-w.results:
		w.results, w.cancel = nil, nil
		if w.canceling {
			w.canceling = false
			w.message = "Agent 密钥读取已取消"
			return
		}
		if result.err != nil {
			w.message = "读取 Agent 密钥失败，请检查套接字后重试"
			return
		}
		w.identities = result.identities
		w.loaded = true
		w.message = ""
	default:
	}
}
func (s *State) selectSSHAgentIdentity(index int) {
	if !s.sshAgentDiscoveryCurrent() || s.sshAgentDiscovery.results != nil || index < 0 || index >= len(s.sshAgentDiscovery.identities) {
		return
	}
	s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint = s.sshAgentDiscovery.identities[index].Fingerprint
}
func (s *State) sshAgentDiscoveryView(c *ui.Context, width float32) {
	s.reconcileSSHAgentDiscovery()
	w := &s.sshAgentDiscovery
	ui.Row(c).Gap(6).Children(func() {
		if w.results != nil {
			caption := "取消读取"
			if w.canceling {
				caption = "正在取消读取…"
			}
			if ui.Button(c, locales.Text(caption)).Disabled(w.canceling).Clicked() {
				s.cancelSSHAgentDiscovery()
			}
		} else if ui.Button(c, locales.Text("读取 Agent 密钥")).Disabled(!s.connectionDraft.MySQLAdvanced.SSH.Enabled || s.listSSHAgentIdentities == nil || s.resolveSSHAgentSocket == nil).Clicked() {
			s.startSSHAgentDiscovery(c.Services())
		}
		if ui.Button(c, locales.Text("依次尝试所有密钥")).Disabled(!s.connectionDraft.MySQLAdvanced.SSH.Enabled || w.results != nil).Clicked() {
			s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint = ""
		}
	})
	if w.results != nil && !w.canceling {
		ui.Text(c, locales.Text("正在读取 Agent 密钥…"))
	}
	if w.message != "" {
		ui.Text(c, locales.Text(w.message)).Width(width).TextColor(theme.Colors(c).Muted)
	}
	if w.loaded && len(w.identities) == 0 {
		ui.Text(c, locales.Text("Agent 未返回密钥；请解锁或添加密钥后重新读取")).Width(width)
	}
	if len(w.identities) > 0 {
		ui.Scroll(c).Width(width).Height(min(float32(180), float32(len(w.identities)*58))).Children(func() {
			for i, identity := range w.identities {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					ui.Text(c, identity.Algorithm+" · "+identity.Comment).SingleLine().FontSize(theme.Font(c, 11))
					choice := ui.Button(c, identity.Fingerprint).Label(fmt.Sprintf(locales.Text("选择 Agent 密钥 %d"), i+1))
					if s.connectionDraft.MySQLAdvanced.SSH.AgentFingerprint == identity.Fingerprint {
						choice.Background(theme.Colors(c).Selection).TextColor(theme.Colors(c).SelectionText)
					}
					if choice.Clicked() {
						s.selectSSHAgentIdentity(i)
					}
				})
			}
		})
	}
}
