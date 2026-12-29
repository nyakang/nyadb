package mqworkspace

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

type Queue struct {
	Name                string
	Messages, Consumers int
	Partitions          int
}
type Exchange struct{ Name, Type string }
type Subscription struct {
	Name               string
	Backlog            int64
	BacklogAvailable   bool
	BacklogSupported   bool
	Consumers          int
	ConsumersAvailable bool
}
type Message struct {
	Body                 []byte
	RoutingKey, Exchange string
	DeliveryTag          uint64
	Redelivered          bool
}

// Provider is the neutral RabbitMQ workspace boundary. The workspace does
// not select a driver or retain the runtime manager.
type Provider interface {
	Queues(context.Context) ([]Queue, error)
	Exchanges(context.Context) ([]Exchange, error)
	DeclareQueue(context.Context, string) error
	Publish(context.Context, string, string, []byte) error
	Receive(context.Context, string) (Message, error)
}

// QueueMutationProvider is implemented by brokers that expose an explicit
// queue deletion operation. It remains optional so products with different
// object models can keep the shared workspace boundary unchanged.
type QueueMutationProvider interface {
	DeleteQueue(context.Context, string) error
}

// PartitionMutationProvider exposes Kafka-style partition expansion.
type PartitionMutationProvider interface {
	IncreasePartitions(context.Context, string, int) error
}

// QueueMaintenanceProvider exposes non-destructive queue maintenance.
type QueueMaintenanceProvider interface {
	PurgeQueue(context.Context, string) error
}

type TopicPolicy struct {
	RetentionMillis int64
	CleanupPolicy   string
}

type TopicPolicyProvider interface {
	TopicPolicy(context.Context, string) (TopicPolicy, error)
	SetTopicPolicy(context.Context, string, int64, string) error
}

// ExchangeMutationProvider exposes optional exchange object management.
type ExchangeMutationProvider interface {
	DeclareExchange(context.Context, string, string) error
	DeleteExchange(context.Context, string) error
}

// BindingMutationProvider exposes optional queue/exchange routing management.
type BindingMutationProvider interface {
	BindQueue(context.Context, string, string, string) error
	UnbindQueue(context.Context, string, string, string) error
}

// SubscriptionProvider is optional for brokers with durable subscriptions.
type SubscriptionListProvider interface {
	Subscriptions(context.Context, string) ([]Subscription, error)
}

type SubscriptionProvider interface {
	SubscriptionListProvider
	CreateSubscription(context.Context, string, string) error
	ResetSubscriptionEarliest(context.Context, string, string) error
	SkipSubscriptionBacklog(context.Context, string, string) error
}

// SubscriptionMutationProvider exposes optional durable-subscription removal.
type SubscriptionMutationProvider interface {
	DeleteSubscription(context.Context, string, string) error
}

type Dependencies struct {
	ProviderFor         func(int64) (Provider, error)
	ProfileName         func(int64) string
	DefaultQueue        func(int64) string
	DefaultSubscription func(int64) string
	ProductLabel        func(int64) string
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
	queues        []Queue
	exchanges     []Exchange
	subscriptions []Subscription
	policy        *TopicPolicy
	message       *Message
	err           error
	status        string
}

type Document struct {
	mu            sync.Mutex
	profileID     int64
	provider      Provider
	name          string
	queue         string
	exchange      string
	routingKey    string
	subscription  string
	payload       string
	status        string
	busy          bool
	closed        bool
	receiving     bool
	cancel        context.CancelFunc
	receiveCancel context.CancelFunc
	results       chan result
	queues        []Queue
	exchanges     []Exchange
	subscriptions []Subscription
	messages      []Message
	policy        *TopicPolicy
	loaded        bool
	partitions    string
	retention     string
	cleanupPolicy string
}

func Open(id int64, deps Dependencies) (*Document, error) {
	if id <= 0 || deps.ProviderFor == nil {
		return nil, fmt.Errorf("invalid RabbitMQ workspace profile")
	}
	p, err := deps.ProviderFor(id)
	if err != nil || p == nil {
		return nil, err
	}
	label := "RabbitMQ"
	if deps.ProductLabel != nil && deps.ProductLabel(id) != "" {
		label = deps.ProductLabel(id)
	}
	name := label + " 控制台"
	if deps.ProfileName != nil && deps.ProfileName(id) != "" {
		name = deps.ProfileName(id) + " · " + label
	}
	queue, routingKey := "nyadb", "nyadb"
	if deps.DefaultQueue != nil && deps.DefaultQueue(id) != "" {
		queue = deps.DefaultQueue(id)
		routingKey = queue
	}
	subscription := "nyadb"
	if deps.DefaultSubscription != nil && deps.DefaultSubscription(id) != "" {
		subscription = deps.DefaultSubscription(id)
	}
	return &Document{profileID: id, provider: p, name: name, queue: queue, routingKey: routingKey, subscription: subscription, partitions: "2", retention: "60000", cleanupPolicy: "delete", status: "就绪", results: make(chan result, 8)}, nil
}

func (d *Document) ProfileID() int64 { return d.profileID }
func (d *Document) Name() string     { return d.name }
func (d *Document) Busy() bool       { return d.busy }
func (d *Document) Status() string   { return d.status }
func (d *Document) Close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	if d.cancel != nil {
		d.cancel()
	}
	if d.receiveCancel != nil {
		d.receiveCancel()
	}
	d.mu.Unlock()
}

func (d *Document) refresh() {
	if d.busy || d.closed {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	p := d.provider
	go func() {
		queues, err := p.Queues(ctx)
		var exchanges []Exchange
		var subscriptions []Subscription
		var policy *TopicPolicy
		if err == nil {
			exchanges, err = p.Exchanges(ctx)
		}
		if err == nil {
			if tp, ok := p.(TopicPolicyProvider); ok {
				for _, item := range queues {
					if item.Name == d.queue {
						value, policyErr := tp.TopicPolicy(ctx, d.queue)
						if policyErr != nil {
							err = policyErr
						} else {
							policy = &value
						}
						break
					}
				}
			}
		}
		if err == nil {
			if sp, ok := p.(SubscriptionListProvider); ok && strings.TrimSpace(d.queue) != "" {
				subscriptions, err = sp.Subscriptions(ctx, d.queue)
			}
		}
		select {
		case d.results <- result{queues: queues, exchanges: exchanges, subscriptions: subscriptions, policy: policy, err: err, status: "已刷新"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) applyTopicPolicy() {
	if d.busy || d.closed || strings.TrimSpace(d.queue) == "" {
		return
	}
	p, ok := d.provider.(TopicPolicyProvider)
	if !ok {
		return
	}
	retention, err := strconv.ParseInt(strings.TrimSpace(d.retention), 10, 64)
	if err != nil || (retention < 1000 && retention != -1) {
		d.status = "保留时长无效"
		return
	}
	queue, cleanup := d.queue, strings.TrimSpace(d.cleanupPolicy)
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	go func() {
		err := p.SetTopicPolicy(ctx, queue, retention, cleanup)
		select {
		case d.results <- result{err: err, status: "Topic 策略已更新"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) subscriptionProvider() (SubscriptionProvider, bool) {
	p, ok := d.provider.(SubscriptionProvider)
	return p, ok
}

func (d *Document) manageSubscription(reset bool) {
	if d.busy || d.closed || strings.TrimSpace(d.queue) == "" || strings.TrimSpace(d.subscription) == "" {
		return
	}
	p, ok := d.subscriptionProvider()
	if !ok {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	queue, sub := d.queue, d.subscription
	go func() {
		var err error
		if reset {
			err = p.ResetSubscriptionEarliest(ctx, queue, sub)
		} else {
			err = p.CreateSubscription(ctx, queue, sub)
		}
		status := "订阅已创建"
		if reset {
			status = "订阅游标已重置"
		}
		select {
		case d.results <- result{err: err, status: status}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) skipSubscriptionBacklog() {
	if d.busy || d.closed || strings.TrimSpace(d.queue) == "" || strings.TrimSpace(d.subscription) == "" {
		return
	}
	p, ok := d.subscriptionProvider()
	if !ok {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	queue, sub := d.queue, d.subscription
	go func() {
		err := p.SkipSubscriptionBacklog(ctx, queue, sub)
		select {
		case d.results <- result{err: err, status: "订阅积压已跳过"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) deleteSubscription() {
	if d.busy || d.closed || strings.TrimSpace(d.queue) == "" || strings.TrimSpace(d.subscription) == "" {
		return
	}
	p, ok := d.provider.(SubscriptionMutationProvider)
	if !ok {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	queue, sub := d.queue, d.subscription
	go func() {
		err := p.DeleteSubscription(ctx, queue, sub)
		select {
		case d.results <- result{err: err, status: "订阅已删除"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) declareQueue() {
	if d.busy || d.closed || strings.TrimSpace(d.queue) == "" {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	queue, p := d.queue, d.provider
	go func() {
		err := p.DeclareQueue(ctx, queue)
		select {
		case d.results <- result{err: err, status: "队列已声明"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) deleteQueue() {
	if d.busy || d.closed || strings.TrimSpace(d.queue) == "" {
		return
	}
	p, ok := d.provider.(QueueMutationProvider)
	if !ok {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	queue := d.queue
	go func() {
		err := p.DeleteQueue(ctx, queue)
		select {
		case d.results <- result{err: err, status: "队列已删除"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) increasePartitions() {
	if d.busy || d.closed || strings.TrimSpace(d.queue) == "" {
		return
	}
	p, ok := d.provider.(PartitionMutationProvider)
	if !ok {
		return
	}
	total, err := strconv.Atoi(strings.TrimSpace(d.partitions))
	if err != nil || total < 1 {
		d.status = "分区总数无效"
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	queue := d.queue
	go func() {
		err := p.IncreasePartitions(ctx, queue, total)
		select {
		case d.results <- result{err: err, status: "分区已扩容"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) purgeQueue() {
	if d.busy || d.closed || strings.TrimSpace(d.queue) == "" {
		return
	}
	p, ok := d.provider.(QueueMaintenanceProvider)
	if !ok {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	queue := d.queue
	go func() {
		err := p.PurgeQueue(ctx, queue)
		select {
		case d.results <- result{err: err, status: "队列积压已清除"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) declareExchange() {
	if d.busy || d.closed || strings.TrimSpace(d.exchange) == "" {
		return
	}
	p, ok := d.provider.(ExchangeMutationProvider)
	if !ok {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	exchange := d.exchange
	go func() {
		err := p.DeclareExchange(ctx, exchange, "direct")
		select {
		case d.results <- result{err: err, status: "Exchange 已声明"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) deleteExchange() {
	if d.busy || d.closed || strings.TrimSpace(d.exchange) == "" {
		return
	}
	p, ok := d.provider.(ExchangeMutationProvider)
	if !ok {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	exchange := d.exchange
	go func() {
		err := p.DeleteExchange(ctx, exchange)
		select {
		case d.results <- result{err: err, status: "Exchange 已删除"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) bindQueue(unbind bool) {
	if d.busy || d.closed || strings.TrimSpace(d.queue) == "" || strings.TrimSpace(d.exchange) == "" {
		return
	}
	p, ok := d.provider.(BindingMutationProvider)
	if !ok {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	queue, exchange, key := d.queue, d.exchange, d.routingKey
	go func() {
		var err error
		status := "队列已绑定"
		if unbind {
			err = p.UnbindQueue(ctx, queue, exchange, key)
			status = "队列绑定已解除"
		} else {
			err = p.BindQueue(ctx, queue, exchange, key)
		}
		select {
		case d.results <- result{err: err, status: status}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) publish() {
	if d.busy || d.closed || strings.TrimSpace(d.routingKey) == "" {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	exchange, key, payload, p := d.exchange, d.routingKey, []byte(d.payload), d.provider
	go func() {
		err := p.Publish(ctx, exchange, key, payload)
		select {
		case d.results <- result{err: err, status: "消息已发布"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) toggleReceive() {
	if d.closed {
		return
	}
	if d.receiving {
		d.receiving = false
		if d.receiveCancel != nil {
			d.receiveCancel()
			d.receiveCancel = nil
		}
		d.status = "实时接收已暂停"
		return
	}
	if strings.TrimSpace(d.queue) == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.receiveCancel, d.receiving = cancel, true
	queue, p := d.queue, d.provider
	go func() {
		for {
			msg, err := p.Receive(ctx, queue)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				select {
				case d.results <- result{err: err, status: "实时接收失败"}:
				case <-ctx.Done():
					return
				}
				return
			}
			select {
			case d.results <- result{message: &msg, status: "收到消息"}:
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (d *Document) consume() {
	for {
		select {
		case r := <-d.results:
			if r.message != nil {
				d.messages = append(d.messages, *r.message)
				d.status = r.status
				continue
			}
			d.busy = false
			d.cancel = nil
			if r.err != nil {
				d.status = r.err.Error()
			} else {
				if r.queues != nil {
					d.queues = r.queues
				}
				if r.exchanges != nil {
					d.exchanges = r.exchanges
				}
				if r.queues != nil || r.exchanges != nil {
					d.loaded = true
				}
				if r.subscriptions != nil {
					d.subscriptions = r.subscriptions
				}
				if r.policy != nil {
					d.policy = r.policy
					d.retention = strconv.FormatInt(r.policy.RetentionMillis, 10)
					d.cleanupPolicy = r.policy.CleanupPolicy
				}
				if r.status == "分区已扩容" {
					d.loaded = false
					d.queues = nil
					d.exchanges = nil
				}
				d.status = r.status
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
			ui.Text(c, "队列").Width(theme.Font(c, 44))
			ui.TextInput(c, &d.queue).Label("队列名称").Grow(1)
			if ui.Button(c, "声明队列").Disabled(d.busy).Clicked() {
				d.declareQueue()
			}
			if _, ok := d.provider.(QueueMutationProvider); ok {
				if ui.Button(c, "删除队列").Disabled(d.busy).Clicked() {
					d.deleteQueue()
				}
			}
			if _, ok := d.provider.(PartitionMutationProvider); ok {
				ui.TextInput(c, &d.partitions).Label("总分区数").Width(theme.Font(c, 100))
				if ui.Button(c, "扩容分区").Disabled(d.busy).Clicked() {
					d.increasePartitions()
				}
			}
			if _, ok := d.provider.(QueueMaintenanceProvider); ok {
				if ui.Button(c, "清除积压").Disabled(d.busy).Clicked() {
					d.purgeQueue()
				}
			}
			if ui.Button(c, "刷新").Disabled(d.busy).Clicked() {
				d.refresh()
			}
		})
		if _, ok := d.provider.(TopicPolicyProvider); ok {
			ui.Row(c).Gap(6).Children(func() {
				ui.Text(c, "Topic 策略").Width(theme.Font(c, 70))
				ui.TextInput(c, &d.retention).Label("Retention ms").Width(theme.Font(c, 130))
				ui.TextInput(c, &d.cleanupPolicy).Label("Cleanup policy").Width(theme.Font(c, 140))
				if ui.Button(c, "更新 Topic 策略").Disabled(d.busy).Clicked() {
					d.applyTopicPolicy()
				}
				if d.policy != nil {
					ui.Text(c, fmt.Sprintf("当前 %d ms · %s", d.policy.RetentionMillis, d.policy.CleanupPolicy)).TextColor(p.Muted)
				}
			})
		}
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "发布").Width(theme.Font(c, 44))
			ui.TextInput(c, &d.exchange).Label("Exchange").Width(theme.Font(c, 120))
			ui.TextInput(c, &d.routingKey).Label("Routing key").Width(theme.Font(c, 150))
			ui.TextInput(c, &d.payload).Label("Payload").Grow(1)
			if _, ok := d.provider.(ExchangeMutationProvider); ok {
				if ui.Button(c, "声明 Exchange").Disabled(d.busy).Clicked() {
					d.declareExchange()
				}
				if ui.Button(c, "删除 Exchange").Disabled(d.busy).Clicked() {
					d.deleteExchange()
				}
			}
			if _, ok := d.provider.(BindingMutationProvider); ok {
				if ui.Button(c, "绑定队列").Disabled(d.busy).Clicked() {
					d.bindQueue(false)
				}
				if ui.Button(c, "解除绑定").Disabled(d.busy).Clicked() {
					d.bindQueue(true)
				}
			}
			if ui.Button(c, "发布消息").Disabled(d.busy).Clicked() {
				d.publish()
			}
		})
		if _, ok := d.provider.(SubscriptionListProvider); ok {
			ui.Row(c).Gap(6).Children(func() {
				ui.Text(c, "订阅").Width(theme.Font(c, 44))
				ui.TextInput(c, &d.subscription).Label("订阅名称").Grow(1)
				if _, ok := d.subscriptionProvider(); ok {
					if ui.Button(c, "创建订阅").Disabled(d.busy).Clicked() {
						d.manageSubscription(false)
					}
					if ui.Button(c, "重置到最早").Disabled(d.busy).Clicked() {
						d.manageSubscription(true)
					}
					if ui.Button(c, "跳过积压").Disabled(d.busy).Clicked() {
						d.skipSubscriptionBacklog()
					}
				}
				if _, ok := d.provider.(SubscriptionMutationProvider); ok {
					if ui.Button(c, "删除订阅").Disabled(d.busy).Clicked() {
						d.deleteSubscription()
					}
				}
			})
		}
		ui.Row(c).Gap(6).Children(func() {
			label := "开始实时接收"
			if d.receiving {
				label = "暂停实时接收"
			}
			if ui.Button(c, label).Disabled(d.busy).Clicked() {
				d.toggleReceive()
			}
			ui.Text(c, d.status).TextColor(p.Muted)
		})
		ui.Text(c, fmt.Sprintf("队列 %d · Exchange %d · 订阅 %d · 消息 %d", len(d.queues), len(d.exchanges), len(d.subscriptions), len(d.messages))).TextColor(p.Muted)
		for _, q := range d.queues {
			if q.Partitions > 0 {
				ui.Text(c, fmt.Sprintf("队列 %s · 分区 %d · 消息 %d · 消费者 %d", q.Name, q.Partitions, q.Messages, q.Consumers)).SingleLine()
			} else {
				ui.Text(c, fmt.Sprintf("队列 %s · 消息 %d · 消费者 %d", q.Name, q.Messages, q.Consumers)).SingleLine()
			}
		}
		for _, e := range d.exchanges {
			ui.Text(c, fmt.Sprintf("Exchange %s · %s", e.Name, e.Type)).SingleLine()
		}
		for _, sub := range d.subscriptions {
			parts := []string{"订阅 " + sub.Name}
			if sub.BacklogSupported {
				backlog := "积压不可用"
				if sub.BacklogAvailable {
					backlog = fmt.Sprintf("积压 %d", sub.Backlog)
				}
				parts = append(parts, backlog)
			}
			if sub.ConsumersAvailable {
				parts = append(parts, fmt.Sprintf("消费者 %d", sub.Consumers))
			}
			ui.Text(c, strings.Join(parts, " · ")).SingleLine()
		}
		for _, m := range d.messages {
			ui.Text(c, fmt.Sprintf("%s · %s", m.RoutingKey, payload(m.Body))).SingleLine()
		}
	})
}

func payload(b []byte) string {
	for _, x := range b {
		if x < 0x20 && x != '\n' && x != '\r' && x != '\t' {
			return "base64:" + base64.StdEncoding.EncodeToString(b)
		}
	}
	return string(b)
}
