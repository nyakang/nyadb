package shell

import (
	"bytes"
	"context"
	"io"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	mqttsvc "github.com/nyakang/nyadb/internal/services/mqtt"
	"github.com/nyakang/nyadb/internal/ui/mqttworkspace"
)

func TestMQTTPublicConnectionUIAndExplicitRecoveryFixture(t *testing.T) {
	if os.Getenv("NYADB_MQTT_SHELL_IT") != "1" {
		t.Skip("requires explicit disposable MQTT broker")
	}
	port, err := strconv.Atoi(os.Getenv("NYADB_MQTT_PORT"))
	if err != nil || port < 1 || port > 65535 {
		t.Fatal("NYADB_MQTT_PORT required")
	}
	s, tt, service, _ := profileTestState(t)
	var exported bytes.Buffer
	s.SetMQTTFiles(func(string) (string, error) { return "mqtt-history.jsonl", nil }, func(_ string, write func(io.Writer) error) error {
		exported.Reset()
		return write(&exported)
	})
	s.runtime.Register(connections.MQTT, dbruntime.ProviderFunc(func(ctx context.Context, p connections.Profile, secret string) (contract.Session, error) {
		return mqttsvc.OpenSession(ctx, p, secret)
	}))
	p, _ := connections.Defaults(connections.MQTT)
	p.Name = "MQTT live"
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	p, err = service.Create(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	s.loadProfiles()
	s.selectProfileByName(p.Name)
	s.startMySQLSession(ui.Services{})
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && s.sessions.StatusFor(p.ID) == "连接中" {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if status := s.sessions.StatusFor(p.ID); status != "已连接" {
		t.Fatalf("MQTT UI connection failed: %s", s.sessions.Current().Error)
	}
	if s.sessions.Current().Kind != connections.MQTT {
		t.Fatal("UI lost MQTT identity")
	}
	provider, err := s.runtime.Underlying(p.ID)
	if err != nil {
		t.Fatal("MQTT provider unavailable")
	}
	mqttProvider, ok := provider.(mqttworkspace.Provider)
	if !ok {
		t.Fatal("MQTT provider does not expose console surface")
	}
	if err := mqttProvider.Publish(context.Background(), "nyadb/integration", []byte("hello mqtt"), false); err != nil {
		t.Fatal(err)
	}
	if !s.OpenMQTTConsole(p.ID) || s.currentTab().kind != tabMQTT {
		t.Fatal("MQTT console tab did not open")
	}
	d := s.currentTab().mqtt
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("消息 1") {
			break
		}
	}
	if !tt.HasText("消息 1") {
		t.Fatal("MQTT console did not load live history")
	}
	if err := tt.Click("导出消息历史"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && d.Busy(); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if d.Busy() || !bytes.Contains(exported.Bytes(), []byte("nyadb/integration")) {
		t.Fatalf("MQTT history export failed: busy=%v bytes=%q", d.Busy(), exported.Bytes())
	}
	if err := mqttProvider.SaveTopic(context.Background(), connections.MQTTTopic{Topic: "nyadb/live", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("开始实时接收"); err != nil {
		t.Fatal(err)
	}
	peer := p
	peer.ID = p.ID + 1000
	peer.MQTTOptions.ClientID = "nyadb-live-publisher"
	peerSession, err := mqttsvc.OpenSession(context.Background(), peer, "")
	if err != nil {
		t.Fatal(err)
	}
	peerPublisher, ok := peerSession.(interface {
		Publish(context.Context, string, []byte, bool) error
	})
	if !ok {
		_ = peerSession.Close()
		t.Fatal("MQTT peer does not publish")
	}
	if err := peerPublisher.Publish(context.Background(), "nyadb/live", []byte("external live"), false); err != nil {
		_ = peerSession.Close()
		t.Fatal(err)
	}
	_ = peerSession.Close()
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("消息 2") {
			break
		}
	}
	if !tt.HasText("nyadb/live") {
		t.Fatal("MQTT console did not receive external live message")
	}
	if err := tt.Click("暂停实时接收"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"主题", "消息内容", "订阅", "发布"} {
		if !tt.HasText(label) {
			t.Fatalf("MQTT console missing %q", label)
		}
	}
	s.disconnectMySQLProfile(p.ID)
	if s.sessions.StatusFor(p.ID) == "已连接" {
		t.Fatal("MQTT disconnect did not settle")
	}
}
