package shell

import (
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/mqttworkspace"
	"io"
)

func (s *State) mqttWorkspaceDependencies() mqttworkspace.Dependencies {
	return mqttworkspace.Dependencies{
		ProviderFor: func(id int64) (mqttworkspace.Provider, error) {
			if s.runtime == nil {
				return nil, contract.ErrRevoked
			}
			session, err := s.runtime.Underlying(id)
			if err != nil {
				return nil, err
			}
			provider, ok := session.(mqttworkspace.Provider)
			if !ok {
				return nil, contract.ErrRevoked
			}
			return provider, nil
		},
		ProfileName: s.profileName,
	}
}

// SetMQTTFiles injects native save and atomic write operations owned by the
// shell/bootstrap layer. MQTT workspace code never opens paths directly.
func (s *State) SetMQTTFiles(pick func(string) (string, error), write func(string, func(io.Writer) error) error) {
	if s.mqttWorkspace == nil {
		return
	}
	s.mqttWorkspace.SetFiles(pick, write)
}

func (s *State) OpenMQTTConsole(profileID int64) bool {
	if s.mqttWorkspace == nil || profileID <= 0 {
		return false
	}
	for _, tab := range s.tabs {
		if tab.kind == tabMQTT && tab.profileID() == profileID {
			s.selectTab(tab.id)
			return true
		}
	}
	d, err := s.mqttWorkspace.Open(profileID)
	if err != nil {
		s.status = "MQTT 控制台无法打开：" + err.Error()
		return false
	}
	s.nextTabID++
	t := &tab{id: s.nextTabID, kind: tabMQTT, title: d.Name(), mqtt: d}
	s.tabs = append(s.tabs, t)
	s.selectTab(t.id)
	return true
}
