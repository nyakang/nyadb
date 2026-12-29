package shell

import (
	"context"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	kafkasvc "github.com/nyakang/nyadb/internal/services/kafka"
	pulsarsvc "github.com/nyakang/nyadb/internal/services/pulsar"
	"github.com/nyakang/nyadb/internal/services/rabbitmq"
	rocketmqsvc "github.com/nyakang/nyadb/internal/services/rocketmq"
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
				case connections.RocketMQ:
					if session, ok := raw.(*rocketmqsvc.Session); ok {
						return rocketWorkspaceProvider{session}, nil
					}
				case connections.Pulsar:
					if session, ok := raw.(*pulsarsvc.Session); ok {
						return pulsarWorkspaceProvider{session}, nil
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
					if p.Kind == connections.RocketMQ {
						return "RocketMQ"
					}
					if p.Kind == connections.Pulsar {
						return "Pulsar"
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
					if p.Kind == connections.RocketMQ && p.RocketMQOptions.Topic != "" {
						return p.RocketMQOptions.Topic
					}
					if p.Kind == connections.Pulsar && p.PulsarOptions.Topic != "" {
						return p.PulsarOptions.Topic
					}
				}
			}
			return ""
		},
		DefaultSubscription: func(id int64) string {
			for _, p := range s.navigation.Profiles() {
				if p.ID == id && p.Kind == connections.Pulsar {
					return p.PulsarOptions.Subscription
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
func (p rabbitWorkspaceProvider) DeleteQueue(ctx context.Context, name string) error {
	return p.session.DeleteQueue(ctx, name)
}
func (p rabbitWorkspaceProvider) PurgeQueue(ctx context.Context, name string) error {
	return p.session.PurgeQueue(ctx, name)
}
func (p rabbitWorkspaceProvider) DeclareExchange(ctx context.Context, name, kind string) error {
	return p.session.DeclareExchange(ctx, name, kind)
}
func (p rabbitWorkspaceProvider) DeleteExchange(ctx context.Context, name string) error {
	return p.session.DeleteExchange(ctx, name)
}
func (p rabbitWorkspaceProvider) BindQueue(ctx context.Context, queue, exchange, routingKey string) error {
	return p.session.BindQueue(ctx, queue, exchange, routingKey)
}
func (p rabbitWorkspaceProvider) UnbindQueue(ctx context.Context, queue, exchange, routingKey string) error {
	return p.session.UnbindQueue(ctx, queue, exchange, routingKey)
}
func (p rabbitWorkspaceProvider) Publish(ctx context.Context, exchange, key string, body []byte) error {
	return p.session.Publish(ctx, exchange, key, body)
}
func (p rabbitWorkspaceProvider) Receive(ctx context.Context, queue string) (mqworkspace.Message, error) {
	m, err := p.session.Receive(ctx, queue)
	return mqworkspace.Message{Body: m.Body, RoutingKey: m.RoutingKey, Exchange: m.Exchange, DeliveryTag: m.DeliveryTag, Redelivered: m.Redelivered}, err
}

type kafkaWorkspaceProvider struct{ session *kafkasvc.Session }

type rocketWorkspaceProvider struct{ session *rocketmqsvc.Session }

type pulsarWorkspaceProvider struct{ session *pulsarsvc.Session }

func (p pulsarWorkspaceProvider) Queues(ctx context.Context) ([]mqworkspace.Queue, error) {
	in, e := p.session.Queues(ctx)
	out := make([]mqworkspace.Queue, len(in))
	for i, q := range in {
		out[i] = mqworkspace.Queue{Name: q.Name, Messages: q.Messages, Consumers: q.Consumers}
	}
	return out, e
}
func (p pulsarWorkspaceProvider) Exchanges(ctx context.Context) ([]mqworkspace.Exchange, error) {
	in, e := p.session.Exchanges(ctx)
	out := make([]mqworkspace.Exchange, len(in))
	for i, x := range in {
		out[i] = mqworkspace.Exchange{Name: x.Name, Type: x.Type}
	}
	return out, e
}
func (p pulsarWorkspaceProvider) DeclareQueue(ctx context.Context, n string) error {
	return p.session.DeclareQueue(ctx, n)
}
func (p pulsarWorkspaceProvider) DeleteQueue(ctx context.Context, n string) error {
	return p.session.DeleteQueue(ctx, n)
}
func (p pulsarWorkspaceProvider) Publish(ctx context.Context, e, k string, b []byte) error {
	return p.session.Publish(ctx, e, k, b)
}
func (p pulsarWorkspaceProvider) Receive(ctx context.Context, n string) (mqworkspace.Message, error) {
	m, e := p.session.Receive(ctx, n)
	return mqworkspace.Message{Body: m.Body, RoutingKey: m.RoutingKey, Exchange: m.Exchange, DeliveryTag: m.DeliveryTag, Redelivered: m.Redelivered}, e
}
func (p pulsarWorkspaceProvider) Subscriptions(ctx context.Context, topic string) ([]mqworkspace.Subscription, error) {
	in, err := p.session.Subscriptions(ctx, topic)
	out := make([]mqworkspace.Subscription, len(in))
	for i, sub := range in {
		out[i] = mqworkspace.Subscription{Name: sub.Name}
	}
	return out, err
}
func (p pulsarWorkspaceProvider) CreateSubscription(ctx context.Context, topic, sub string) error {
	return p.session.CreateSubscription(ctx, topic, sub)
}
func (p pulsarWorkspaceProvider) ResetSubscriptionEarliest(ctx context.Context, topic, sub string) error {
	return p.session.ResetSubscriptionEarliest(ctx, topic, sub)
}
func (p pulsarWorkspaceProvider) SkipSubscriptionBacklog(ctx context.Context, topic, sub string) error {
	return p.session.SkipSubscriptionBacklog(ctx, topic, sub)
}
func (p pulsarWorkspaceProvider) DeleteSubscription(ctx context.Context, topic, sub string) error {
	return p.session.DeleteSubscription(ctx, topic, sub)
}

func (p rocketWorkspaceProvider) Queues(ctx context.Context) ([]mqworkspace.Queue, error) {
	in, e := p.session.Queues(ctx)
	out := make([]mqworkspace.Queue, len(in))
	for i, q := range in {
		out[i] = mqworkspace.Queue{Name: q.Name, Messages: q.Messages, Consumers: q.Consumers}
	}
	return out, e
}
func (p rocketWorkspaceProvider) Exchanges(ctx context.Context) ([]mqworkspace.Exchange, error) {
	in, e := p.session.Exchanges(ctx)
	out := make([]mqworkspace.Exchange, len(in))
	for i, x := range in {
		out[i] = mqworkspace.Exchange{Name: x.Name, Type: x.Type}
	}
	return out, e
}
func (p rocketWorkspaceProvider) DeclareQueue(ctx context.Context, n string) error {
	return p.session.DeclareQueue(ctx, n)
}
func (p rocketWorkspaceProvider) Publish(ctx context.Context, e, k string, b []byte) error {
	return p.session.Publish(ctx, e, k, b)
}
func (p rocketWorkspaceProvider) Receive(ctx context.Context, n string) (mqworkspace.Message, error) {
	m, e := p.session.Receive(ctx, n)
	return mqworkspace.Message{Body: m.Body, RoutingKey: m.RoutingKey, Exchange: m.Exchange, DeliveryTag: m.DeliveryTag, Redelivered: m.Redelivered}, e
}

func (p kafkaWorkspaceProvider) Queues(ctx context.Context) ([]mqworkspace.Queue, error) {
	in, err := p.session.Queues(ctx)
	out := make([]mqworkspace.Queue, len(in))
	for i, q := range in {
		out[i] = mqworkspace.Queue{Name: q.Name, Messages: q.Messages, Consumers: q.Consumers, Partitions: q.Partitions}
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
func (p kafkaWorkspaceProvider) DeleteQueue(ctx context.Context, name string) error {
	return p.session.DeleteQueue(ctx, name)
}
func (p kafkaWorkspaceProvider) IncreasePartitions(ctx context.Context, name string, total int) error {
	return p.session.IncreasePartitions(ctx, name, total)
}
func (p kafkaWorkspaceProvider) TopicPolicy(ctx context.Context, name string) (mqworkspace.TopicPolicy, error) {
	policy, err := p.session.TopicPolicy(ctx, name)
	return mqworkspace.TopicPolicy{RetentionMillis: policy.RetentionMillis, CleanupPolicy: policy.CleanupPolicy}, err
}
func (p kafkaWorkspaceProvider) SetTopicPolicy(ctx context.Context, name string, retentionMillis int64, cleanupPolicy string) error {
	return p.session.SetTopicPolicy(ctx, name, retentionMillis, cleanupPolicy)
}
func (p kafkaWorkspaceProvider) Subscriptions(ctx context.Context, topic string) ([]mqworkspace.Subscription, error) {
	in, err := p.session.Subscriptions(ctx, topic)
	out := make([]mqworkspace.Subscription, len(in))
	for i, sub := range in {
		out[i] = mqworkspace.Subscription{Name: sub.Name, Backlog: sub.Backlog, BacklogAvailable: sub.BacklogAvailable, BacklogSupported: true, Consumers: sub.Consumers, ConsumersAvailable: true}
	}
	return out, err
}
func (p kafkaWorkspaceProvider) DeleteSubscription(ctx context.Context, topic, group string) error {
	return p.session.DeleteSubscription(ctx, topic, group)
}
func (p kafkaWorkspaceProvider) CreateSubscription(ctx context.Context, topic, group string) error {
	return p.session.CreateSubscription(ctx, topic, group)
}
func (p kafkaWorkspaceProvider) ResetSubscriptionEarliest(ctx context.Context, topic, group string) error {
	return p.session.ResetSubscriptionEarliest(ctx, topic, group)
}
func (p kafkaWorkspaceProvider) SkipSubscriptionBacklog(ctx context.Context, topic, group string) error {
	return p.session.SkipSubscriptionBacklog(ctx, topic, group)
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

func (s *State) OpenRocketMQConsole(profileID int64) bool {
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
		s.status = "RocketMQ 控制台无法打开：" + err.Error()
		return false
	}
	s.nextTabID++
	t := &tab{id: s.nextTabID, kind: tabMQ, title: d.Name(), mq: d}
	s.tabs = append(s.tabs, t)
	s.selectTab(t.id)
	return true
}

func (s *State) OpenPulsarConsole(profileID int64) bool {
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
		s.status = "Pulsar 控制台无法打开：" + err.Error()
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
