package mqttworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	mqttsvc "github.com/nyakang/nyadb/internal/services/mqtt"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

type fakeProvider struct {
	topics  []connections.MQTTTopic
	history []mqttsvc.HistoryEntry
	publish int
}

func (f *fakeProvider) Topics() []connections.MQTTTopic {
	return append([]connections.MQTTTopic(nil), f.topics...)
}
func (f *fakeProvider) Messages(string, int) []mqttsvc.HistoryEntry {
	return append([]mqttsvc.HistoryEntry(nil), f.history...)
}
func (f *fakeProvider) SaveTopic(_ context.Context, topic connections.MQTTTopic) error {
	f.topics = append(f.topics, topic)
	return nil
}
func (f *fakeProvider) DeleteTopic(context.Context, string) error { return nil }
func (f *fakeProvider) Publish(_ context.Context, topic string, payload []byte, _ bool) error {
	f.publish++
	f.history = append(f.history, mqttsvc.HistoryEntry{Message: mqttsvc.Message{Topic: topic, Payload: payload}, Sent: true})
	return nil
}
func (f *fakeProvider) ClearMessages() { f.history = nil }
func (f *fakeProvider) ReceiveMessage(ctx context.Context) (mqttsvc.Message, error) {
	<-ctx.Done()
	return mqttsvc.Message{}, ctx.Err()
}

func TestDocumentRefreshesAndRendersMQTTConsole(t *testing.T) {
	fake := &fakeProvider{topics: []connections.MQTTTopic{{Topic: "factory/#", Enabled: true}}}
	d, err := Open(17, Dependencies{ProviderFor: func(int64) (Provider, error) { return fake, nil }, ProfileName: func(int64) string { return "broker" }})
	if err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func(c *ui.Context) {
		theme.Apply(c)
		d.View(c)
	}, 900, 600)
	_ = tt.HasText("主题")
	for i := 0; i < 20 && len(d.topics) == 0; i++ {
		tt.Frame()
		_ = tt.HasText("已刷新")
		tt.Advance(5 * time.Millisecond)
	}
	if d.Name() != "broker · MQTT" || len(d.topics) != 1 {
		t.Fatalf("document state not refreshed: %s %+v", d.Name(), d.topics)
	}
	for _, label := range []string{"主题", "消息内容", "订阅", "取消订阅", "发布", "刷新", "导出消息历史", "清除消息历史", "开始实时接收", "已保存主题 1", "主题 factory/#", "主题树"} {
		if !tt.HasText(label) {
			t.Fatalf("console missing %q", label)
		}
	}
	if err := tt.Click("▾ factory"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("已选择主题：factory") {
		t.Fatal("topic tree did not select a node")
	}
	d.Close()
	d.Close()
}

func TestDocumentExportsImmutableMessageHistoryAsJSONL(t *testing.T) {
	var output bytes.Buffer
	fake := &fakeProvider{history: []mqttsvc.HistoryEntry{{
		Message: mqttsvc.Message{Topic: "factory/status", Payload: []byte{0xff, 'o', 'k'}, QoS: mqttsvc.QoSAtLeastOnce, Retain: true, Dup: true}, Sent: false,
	}}}
	d, err := Open(18, Dependencies{
		ProviderFor: func(int64) (Provider, error) { return fake, nil },
		Files: Files{
			SavePath:    func(string) (string, error) { return "history.jsonl", nil },
			WriteStream: func(_ string, write func(io.Writer) error) error { return write(&output) },
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	d.messages = fake.history
	d.startExport()
	for i := 0; i < 20 && d.busy; i++ {
		time.Sleep(time.Millisecond)
		d.consumeResults()
	}
	if d.busy || d.status != "已导出 1 条消息" {
		t.Fatalf("export did not settle: busy=%v status=%q", d.busy, d.status)
	}
	var got map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &got); err != nil {
		t.Fatal(err)
	}
	if got["topic"] != "factory/status" || got["payload_base64"] != "/29r" || got["direction"] != "received" || got["qos"].(float64) != 1 || got["retain"] != true || got["dup"] != true {
		t.Fatalf("unexpected export %s", output.Bytes())
	}
}

func TestPayloadPreviewPreservesBinaryBytesAsBase64(t *testing.T) {
	if got := payloadPreview([]byte("hello")); got != "hello" {
		t.Fatalf("text preview = %q", got)
	}
	if got := payloadPreview([]byte{0xff, 0x00, 0x01}); got != "base64:/wAB" {
		t.Fatalf("binary preview = %q", got)
	}
}
