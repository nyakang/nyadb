package mqttworkspace

import (
	"context"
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
	for _, label := range []string{"主题", "消息内容", "订阅", "取消订阅", "发布", "刷新", "已保存主题 1", "主题 factory/#", "主题树"} {
		if !tt.HasText(label) {
			t.Fatalf("console missing %q", label)
		}
	}
	d.Close()
	d.Close()
}
