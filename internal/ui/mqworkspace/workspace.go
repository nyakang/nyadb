package mqworkspace

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

type Queue struct {
	Name                string
	Messages, Consumers int
}
type Exchange struct{ Name, Type string }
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

type Dependencies struct {
	ProviderFor  func(int64) (Provider, error)
	ProfileName  func(int64) string
	DefaultQueue func(int64) string
	ProductLabel func(int64) string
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
	queues    []Queue
	exchanges []Exchange
	message   *Message
	err       error
	status    string
}

type Document struct {
	mu            sync.Mutex
	profileID     int64
	provider      Provider
	name          string
	queue         string
	exchange      string
	routingKey    string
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
	messages      []Message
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
	return &Document{profileID: id, provider: p, name: name, queue: queue, routingKey: routingKey, status: "就绪", results: make(chan result, 8)}, nil
}

func (d *Document) ProfileID() int64 { return d.profileID }
func (d *Document) Name() string     { return d.name }
func (d *Document) Busy() bool       { return d.busy }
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
		if err == nil {
			exchanges, err = p.Exchanges(ctx)
		}
		select {
		case d.results <- result{queues: queues, exchanges: exchanges, err: err, status: "已刷新"}:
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
				d.status = r.status
			}
		default:
			return
		}
	}
}

func (d *Document) View(c *ui.Context) {
	d.consume()
	if !d.busy && len(d.queues) == 0 && len(d.exchanges) == 0 {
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
			if ui.Button(c, "刷新").Disabled(d.busy).Clicked() {
				d.refresh()
			}
		})
		ui.Row(c).Gap(6).Children(func() {
			ui.Text(c, "发布").Width(theme.Font(c, 44))
			ui.TextInput(c, &d.exchange).Label("Exchange").Width(theme.Font(c, 120))
			ui.TextInput(c, &d.routingKey).Label("Routing key").Width(theme.Font(c, 150))
			ui.TextInput(c, &d.payload).Label("Payload").Grow(1)
			if ui.Button(c, "发布消息").Disabled(d.busy).Clicked() {
				d.publish()
			}
		})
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
		ui.Text(c, fmt.Sprintf("队列 %d · Exchange %d · 消息 %d", len(d.queues), len(d.exchanges), len(d.messages))).TextColor(p.Muted)
		for _, q := range d.queues {
			ui.Text(c, fmt.Sprintf("队列 %s · 消息 %d · 消费者 %d", q.Name, q.Messages, q.Consumers)).SingleLine()
		}
		for _, e := range d.exchanges {
			ui.Text(c, fmt.Sprintf("Exchange %s · %s", e.Name, e.Type)).SingleLine()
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
