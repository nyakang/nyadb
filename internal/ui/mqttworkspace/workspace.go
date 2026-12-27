package mqttworkspace

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	mqttsvc "github.com/nyakang/nyadb/internal/services/mqtt"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

// Provider is the neutral MQTT console boundary. The workspace never selects
// a broker implementation or retains a runtime manager.
type Provider interface {
	Topics() []connections.MQTTTopic
	Messages(string, int) []mqttsvc.HistoryEntry
	SaveTopic(context.Context, connections.MQTTTopic) error
	DeleteTopic(context.Context, string) error
	Publish(context.Context, string, []byte, bool) error
	ClearMessages()
	ReceiveMessage(context.Context) (mqttsvc.Message, error)
}

type Dependencies struct {
	ProviderFor func(int64) (Provider, error)
	ProfileName func(int64) string
	Files       Files
}

// Files keeps native file selection and atomic writing in the shell. The
// workspace only supplies an immutable history snapshot to WriteStream.
type Files struct {
	SavePath    func(string) (string, error)
	WriteStream func(string, func(io.Writer) error) error
}

type State struct{ deps Dependencies }

func New(deps Dependencies) *State                       { return &State{deps: deps} }
func (s *State) Open(profileID int64) (*Document, error) { return Open(profileID, s.deps) }
func (s *State) SetFiles(pick func(string) (string, error), write func(string, func(io.Writer) error) error) {
	s.deps.Files = Files{SavePath: pick, WriteStream: write}
}
func (s *State) Close(d *Document) {
	if d != nil {
		d.Close()
	}
}

type result struct {
	topics   []connections.MQTTTopic
	messages []mqttsvc.HistoryEntry
	tree     []TopicNode
	err      error
	message  string
	received bool
}

type historyExportEntry struct {
	Topic         string      `json:"topic"`
	PayloadBase64 string      `json:"payload_base64"`
	PayloadText   string      `json:"payload_text,omitempty"`
	QoS           mqttsvc.QoS `json:"qos"`
	Retain        bool        `json:"retain"`
	Dup           bool        `json:"dup"`
	Direction     string      `json:"direction"`
	Timestamp     time.Time   `json:"timestamp"`
}

// TopicNode is a read-only presentation tree built from saved filters and
// observed message topics. It carries no broker state or mutable provider data.
type TopicNode struct {
	Name     string
	FullName string
	Children []TopicNode
}

type Document struct {
	mu              sync.Mutex
	profileID       int64
	provider        Provider
	name            string
	topic           string
	payload         string
	filter          string
	status          string
	busy            bool
	started         bool
	closed          bool
	cancel          context.CancelFunc
	receiveCancel   context.CancelFunc
	receiving       bool
	results         chan result
	files           Files
	topics          []connections.MQTTTopic
	messages        []mqttsvc.HistoryEntry
	tree            []TopicNode
	selectedMessage int
	selectedTopic   string
	expandedTopics  map[string]bool
}

func Open(id int64, deps Dependencies) (*Document, error) {
	if id <= 0 || deps.ProviderFor == nil {
		return nil, fmt.Errorf("invalid MQTT workspace profile")
	}
	provider, err := deps.ProviderFor(id)
	if err != nil || provider == nil {
		return nil, err
	}
	name := "MQTT 控制台"
	if deps.ProfileName != nil && deps.ProfileName(id) != "" {
		name = deps.ProfileName(id) + " · MQTT"
	}
	return &Document{profileID: id, provider: provider, name: name, status: "就绪", files: deps.Files, selectedMessage: -1, expandedTopics: make(map[string]bool), results: make(chan result, 4)}, nil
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

func (d *Document) startRefresh() {
	if d.busy || d.closed {
		return
	}
	d.busy, d.started = true, true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	provider := d.provider
	filter := d.filter
	go func() {
		topics := provider.Topics()
		messages := provider.Messages(filter, 200)
		select {
		case d.results <- result{topics: topics, messages: messages, tree: BuildTopicTree(topics, messages), message: "已刷新"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) startPublish() {
	if d.busy || d.closed || strings.TrimSpace(d.topic) == "" {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	topic, payload, filter, provider := d.topic, d.payload, d.filter, d.provider
	go func() {
		err := provider.Publish(ctx, topic, []byte(payload), false)
		var topics []connections.MQTTTopic
		var messages []mqttsvc.HistoryEntry
		var tree []TopicNode
		if err == nil {
			topics, messages = provider.Topics(), provider.Messages(filter, 200)
			tree = BuildTopicTree(topics, messages)
		}
		select {
		case d.results <- result{err: err, topics: topics, messages: messages, tree: tree, message: "消息已发布"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) startSubscribe() {
	if d.busy || d.closed || strings.TrimSpace(d.topic) == "" {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	topic, provider := d.topic, d.provider
	go func() {
		err := provider.SaveTopic(ctx, connections.MQTTTopic{Topic: topic, Enabled: true})
		var topics []connections.MQTTTopic
		if err == nil {
			topics = provider.Topics()
		}
		select {
		case d.results <- result{err: err, topics: topics, message: "主题已订阅"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) startUnsubscribe() {
	if d.busy || d.closed || strings.TrimSpace(d.topic) == "" {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	topic, provider := d.topic, d.provider
	go func() {
		err := provider.DeleteTopic(ctx, topic)
		var topics []connections.MQTTTopic
		if err == nil {
			topics = provider.Topics()
		}
		select {
		case d.results <- result{err: err, topics: topics, message: "主题已取消订阅"}:
		case <-ctx.Done():
		}
	}()
}

func (d *Document) startExport() {
	if d.busy || d.closed || len(d.messages) == 0 || d.files.SavePath == nil || d.files.WriteStream == nil {
		return
	}
	d.busy = true
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	files := d.files
	history := append([]mqttsvc.HistoryEntry(nil), d.messages...)
	go func() {
		path, err := files.SavePath("mqtt-history.jsonl")
		if err == nil && path != "" {
			err = ctx.Err()
			if err == nil {
				err = files.WriteStream(path, func(w io.Writer) error {
					encoder := json.NewEncoder(w)
					for _, item := range history {
						entry := historyExportEntry{
							Topic: item.Topic, PayloadBase64: base64.StdEncoding.EncodeToString(item.Payload),
							QoS: item.QoS, Retain: item.Retain, Dup: item.Dup,
							Direction: map[bool]string{true: "sent", false: "received"}[item.Sent], Timestamp: item.ReceivedAt,
						}
						if strings.ToValidUTF8(string(item.Payload), "") != "" {
							entry.PayloadText = string(item.Payload)
						}
						if err := encoder.Encode(entry); err != nil {
							return err
						}
					}
					return nil
				})
			}
		}
		select {
		case d.results <- result{err: err, message: fmt.Sprintf("已导出 %d 条消息", len(history))}:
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
	ctx, cancel := context.WithCancel(context.Background())
	d.receiveCancel, d.receiving = cancel, true
	provider := d.provider
	go func() {
		for {
			readCtx, readCancel := context.WithTimeout(ctx, 750*time.Millisecond)
			_, err := provider.ReceiveMessage(readCtx)
			readCancel()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				if errors.Is(err, context.DeadlineExceeded) {
					continue
				}
				// A short deadline yields the session lock to publish/subscribe.
				// Other errors are surfaced while keeping the explicit receive
				// switch enabled for a possible reconnect.
				select {
				case d.results <- result{err: err, message: "实时接收失败", received: true}:
				case <-ctx.Done():
					return
				}
				if err.Error() == "MQTT connection failed" {
					return
				}
				continue
			}
			select {
			case d.results <- result{received: true, message: "收到消息"}:
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (d *Document) clearHistory() {
	if d.busy || d.closed || len(d.messages) == 0 {
		return
	}
	d.provider.ClearMessages()
	d.messages = nil
	d.tree = BuildTopicTree(d.topics, nil)
	d.status = "消息历史已清除"
}

func (d *Document) consumeResults() {
	for {
		select {
		case item := <-d.results:
			if item.received && item.err != nil {
				d.receiving = false
				d.receiveCancel = nil
			}
			if !item.received {
				d.busy = false
				d.cancel = nil
			}
			if item.err != nil {
				d.status = item.err.Error()
			} else {
				if item.received {
					d.messages = d.provider.Messages(d.filter, 200)
					d.tree = BuildTopicTree(d.topics, d.messages)
				}
				if item.topics != nil {
					d.topics = item.topics
				}
				if item.messages != nil {
					d.messages = item.messages
				}
				if item.tree != nil {
					d.tree = item.tree
				}
				d.status = item.message
			}
		default:
			return
		}
	}
}

func (d *Document) View(c *ui.Context) {
	d.consumeResults()
	if !d.started {
		d.startRefresh()
	}
	p := theme.Colors(c)
	ui.Column(c).Fill().Padding(12, 14).Gap(8).Background(p.Panel).Children(func() {
		ui.Row(c).Height(theme.RowHeight(c, 30)).Gap(6).Children(func() {
			ui.Text(c, "主题").Width(theme.Font(c, 44))
			ui.TextInput(c, &d.topic).Label("主题").Grow(1).Height(theme.RowHeight(c, 26))
			if ui.Button(c, "订阅").Disabled(d.busy).Clicked() {
				d.startSubscribe()
			}
			if ui.Button(c, "取消订阅").Disabled(d.busy).Clicked() {
				d.startUnsubscribe()
			}
			if ui.Button(c, "刷新").Disabled(d.busy).Clicked() {
				d.startRefresh()
			}
		})
		ui.Row(c).Height(theme.RowHeight(c, 62)).Gap(6).Children(func() {
			ui.Text(c, "消息").Width(theme.Font(c, 44))
			ui.TextInput(c, &d.payload).Label("消息内容").Grow(1).Height(theme.RowHeight(c, 52))
			if ui.Button(c, "发布").Disabled(d.busy).Clicked() {
				d.startPublish()
			}
		})
		ui.Row(c).Height(theme.RowHeight(c, 27)).Gap(6).Children(func() {
			ui.Text(c, "过滤").Width(theme.Font(c, 44))
			ui.TextInput(c, &d.filter).Label("主题过滤").Grow(1).Height(theme.RowHeight(c, 25))
			ui.Text(c, d.status).TextColor(p.Muted)
		})
		ui.Row(c).Height(theme.RowHeight(c, 27)).Gap(6).Children(func() {
			if ui.Button(c, "导出消息历史").Disabled(d.busy || len(d.messages) == 0 || d.files.SavePath == nil || d.files.WriteStream == nil).Clicked() {
				d.startExport()
			}
			if ui.Button(c, "清除消息历史").Disabled(d.busy || len(d.messages) == 0).Clicked() {
				d.clearHistory()
			}
			label := "开始实时接收"
			if d.receiving {
				label = "暂停实时接收"
			}
			if ui.Button(c, label).Disabled(d.busy).Clicked() {
				d.toggleReceive()
			}
		})
		ui.Box(c).Height(1).Background(p.Border)
		ui.Text(c, fmt.Sprintf("已保存主题 %d · 消息 %d", len(d.topics), len(d.messages))).TextColor(p.Muted)
		for _, topic := range d.topics {
			alias := ""
			if topic.Alias != "" {
				alias = " · " + topic.Alias
			}
			ui.Text(c, fmt.Sprintf("主题 %s%s · QoS %d", topic.Topic, alias, topic.QoS)).SingleLine().TextColor(p.Muted)
		}
		if len(d.tree) > 0 {
			ui.Text(c, "主题树").TextColor(p.Muted)
			for _, node := range d.tree {
				renderTopicNode(c, node, 0, d.expandedTopics, &d.selectedTopic)
			}
			if d.selectedTopic != "" {
				ui.Text(c, "已选择主题："+d.selectedTopic).TextColor(p.Muted)
			}
		}
		for i, item := range d.messages {
			prefix := "收到"
			if item.Sent {
				prefix = "发送"
			}
			label := fmt.Sprintf("[%s] %s  %s", prefix, item.Topic, payloadPreview(item.Payload))
			if ui.Button(c, label).Clicked() {
				d.selectedMessage = i
			}
		}
		if d.selectedMessage >= 0 && d.selectedMessage < len(d.messages) {
			item := d.messages[d.selectedMessage]
			ui.Text(c, "消息详情").TextColor(p.Muted)
			ui.Text(c, "主题："+item.Topic).SingleLine()
			ui.Text(c, "Payload Base64："+base64.StdEncoding.EncodeToString(item.Payload)).SingleLine()
			if utf8.Valid(item.Payload) {
				ui.Text(c, "Payload 文本："+string(item.Payload)).SingleLine()
			}
		}
	})
}

func payloadPreview(payload []byte) string {
	if utf8.Valid(payload) {
		return string(payload)
	}
	return "base64:" + base64.StdEncoding.EncodeToString(payload)
}

func renderTopicNode(c *ui.Context, node TopicNode, depth int, expanded map[string]bool, selected *string) {
	open, ok := expanded[node.FullName]
	if !ok {
		open = true
	}
	marker := "▸"
	if len(node.Children) > 0 && open {
		marker = "▾"
	}
	if ui.Button(c, strings.Repeat("  ", depth)+marker+" "+node.Name).Clicked() {
		*selected = node.FullName
		if len(node.Children) > 0 {
			expanded[node.FullName] = !open
		}
	}
	if open {
		for _, child := range node.Children {
			renderTopicNode(c, child, depth+1, expanded, selected)
		}
	}
}

// BuildTopicTree creates deterministic topic hierarchy without treating + or
// # as actual observed descendants. Filters remain visible as authored nodes.
func BuildTopicTree(saved []connections.MQTTTopic, messages []mqttsvc.HistoryEntry) []TopicNode {
	paths := make(map[string]bool)
	for _, topic := range saved {
		paths[topic.Topic] = true
	}
	for _, message := range messages {
		paths[message.Topic] = true
	}
	var root []TopicNode
	for path := range paths {
		parts := strings.Split(path, "/")
		insertTopicNode(&root, parts, "")
	}
	sortTopicNodes(root)
	return root
}

func insertTopicNode(nodes *[]TopicNode, parts []string, prefix string) {
	if len(parts) == 0 {
		return
	}
	full := parts[0]
	if prefix != "" {
		full = prefix + "/" + parts[0]
	}
	index := -1
	for i := range *nodes {
		if (*nodes)[i].Name == parts[0] {
			index = i
			break
		}
	}
	if index < 0 {
		*nodes = append(*nodes, TopicNode{Name: parts[0], FullName: full})
		index = len(*nodes) - 1
	}
	insertTopicNode(&(*nodes)[index].Children, parts[1:], full)
}

func sortTopicNodes(nodes []TopicNode) {
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })
	for i := range nodes {
		sortTopicNodes(nodes[i].Children)
	}
}
