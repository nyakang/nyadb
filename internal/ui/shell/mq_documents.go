package shell

import (
	"context"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	kafkasvc "github.com/nyakang/nyadb/internal/services/kafka"
	"github.com/nyakang/nyadb/internal/services/rabbitmq"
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
			for _, p := range s.navigation.Profiles() {
				if p.ID != id {
					continue
				}
				switch p.Kind {
				case connections.RabbitMQ:
					if session, ok := raw.(*rabbitmq.Session); ok {
						return rabbitWorkspaceProvider{session}, nil
					}
				case connections.Kafka:
					if session, ok := raw.(*kafkasvc.Session); ok {
						return kafkaWorkspaceProvider{session}, nil
					}
				}
			}
			return nil, contract.ErrRevoked
		},
		ProfileName: s.profileName,
		ProductLabel: func(id int64) string {
			for _, p := range s.navigation.Profiles() {
				if p.ID == id {
					if p.Kind == connections.Kafka {
						return "Kafka"
					}
					return "RabbitMQ"
				}
			}
			return "RabbitMQ"
		},
		DefaultQueue: func(id int64) string {
			for _, p := range s.navigation.Profiles() {
				if p.ID == id {
					if p.Kind == connections.RabbitMQ && p.RabbitMQOptions.Queue != "" {
						return p.RabbitMQOptions.Queue
					}
					if p.Kind == connections.Kafka && p.KafkaOptions.Topic != "" {
						return p.KafkaOptions.Topic
					}
				}
			}
			return ""
		},
	}
}

type rabbitWorkspaceProvider struct{ session *rabbitmq.Session }

func (p rabbitWorkspaceProvider) Queues(ctx context.Context) ([]mqworkspace.Queue, error) {
	in, err := p.session.Queues(ctx)
	out := make([]mqworkspace.Queue, len(in))
	for i, q := range in {
		out[i] = mqworkspace.Queue{Name: q.Name, Messages: q.Messages, Consumers: q.Consumers}
	}
	return out, err
}
func (p rabbitWorkspaceProvider) Exchanges(ctx context.Context) ([]mqworkspace.Exchange, error) {
	in, err := p.session.Exchanges(ctx)
	out := make([]mqworkspace.Exchange, len(in))
	for i, e := range in {
		out[i] = mqworkspace.Exchange{Name: e.Name, Type: e.Type}
	}
	return out, err
}
func (p rabbitWorkspaceProvider) DeclareQueue(ctx context.Context, name string) error {
	return p.session.DeclareQueue(ctx, name)
}
func (p rabbitWorkspaceProvider) Publish(ctx context.Context, exchange, key string, body []byte) error {
	return p.session.Publish(ctx, exchange, key, body)
}
func (p rabbitWorkspaceProvider) Receive(ctx context.Context, queue string) (mqworkspace.Message, error) {
	m, err := p.session.Receive(ctx, queue)
	return mqworkspace.Message{Body: m.Body, RoutingKey: m.RoutingKey, Exchange: m.Exchange, DeliveryTag: m.DeliveryTag, Redelivered: m.Redelivered}, err
}

type kafkaWorkspaceProvider struct{ session *kafkasvc.Session }

func (p kafkaWorkspaceProvider) Queues(ctx context.Context) ([]mqworkspace.Queue, error) {
	in, err := p.session.Queues(ctx)
	out := make([]mqworkspace.Queue, len(in))
	for i, q := range in {
		out[i] = mqworkspace.Queue{Name: q.Name, Messages: q.Messages, Consumers: q.Consumers}
	}
	return out, err
}
func (p kafkaWorkspaceProvider) Exchanges(ctx context.Context) ([]mqworkspace.Exchange, error) {
	in, err := p.session.Exchanges(ctx)
	out := make([]mqworkspace.Exchange, len(in))
	for i, e := range in {
		out[i] = mqworkspace.Exchange{Name: e.Name, Type: e.Type}
	}
	return out, err
}
func (p kafkaWorkspaceProvider) DeclareQueue(ctx context.Context, name string) error {
	return p.session.DeclareQueue(ctx, name)
}
func (p kafkaWorkspaceProvider) Publish(ctx context.Context, exchange, key string, body []byte) error {
	return p.session.Publish(ctx, exchange, key, body)
}
func (p kafkaWorkspaceProvider) Receive(ctx context.Context, queue string) (mqworkspace.Message, error) {
	m, err := p.session.Receive(ctx, queue)
	return mqworkspace.Message{Body: m.Body, RoutingKey: m.RoutingKey, Exchange: m.Exchange, DeliveryTag: m.DeliveryTag, Redelivered: m.Redelivered}, err
}

func (s *State) OpenKafkaConsole(profileID int64) bool {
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
		s.status = "Kafka 控制台无法打开：" + err.Error()
		return false
	}
	s.nextTabID++
	t := &tab{id: s.nextTabID, kind: tabMQ, title: d.Name(), mq: d}
	s.tabs = append(s.tabs, t)
	s.selectTab(t.id)
	return true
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
