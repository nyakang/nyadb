package shell

import (
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/mqworkspace"
)

func (s *State) mqWorkspaceDependencies() mqworkspace.Dependencies {
	return mqworkspace.Dependencies{
		ProviderFor: func(id int64) (mqworkspace.Provider, error) {
			if s.runtime == nil {
				return nil, contract.ErrRevoked
			}
			raw, err := s.runtime.Underlying(id)
			if err != nil {
				return nil, err
			}
			provider, ok := raw.(mqworkspace.Provider)
			if !ok {
				return nil, contract.ErrRevoked
			}
			return provider, nil
		},
		ProfileName: s.profileName,
		DefaultQueue: func(id int64) string {
			for _, p := range s.navigation.Profiles() {
				if p.ID == id && p.RabbitMQOptions.Queue != "" {
					return p.RabbitMQOptions.Queue
				}
			}
			return ""
		},
	}
}

func (s *State) OpenRabbitMQConsole(profileID int64) bool {
	if s.mqWorkspace == nil || profileID <= 0 {
		return false
	}
	for _, tab := range s.tabs {
		if tab.kind == tabMQ && tab.profileID() == profileID {
			s.selectTab(tab.id)
			return true
		}
	}
	d, err := s.mqWorkspace.Open(profileID)
	if err != nil {
		s.status = "RabbitMQ 控制台无法打开：" + err.Error()
		return false
	}
	s.nextTabID++
	t := &tab{id: s.nextTabID, kind: tabMQ, title: d.Name(), mq: d}
	s.tabs = append(s.tabs, t)
	s.selectTab(t.id)
	return true
}
