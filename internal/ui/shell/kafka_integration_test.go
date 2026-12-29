package shell

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/services/connections"
	"github.com/nyakang/nyadb/internal/services/dbruntime"
	kafkasvc "github.com/nyakang/nyadb/internal/services/kafka"
)

func TestKafkaPublicConnectionAndConsole(t *testing.T) {
	if os.Getenv("NYADB_KAFKA_SHELL_IT") != "1" {
		t.Skip("requires explicit disposable Kafka broker")
	}
	s, tt, service, _ := profileTestState(t)
	s.runtime.Register(connections.Kafka, dbruntime.ProviderFunc(kafkasvc.OpenSession))
	p, err := connections.Defaults(connections.Kafka)
	if err != nil {
		t.Fatal(err)
	}
	p.Name, p.Host, p.Port = "Kafka live", "127.0.0.1", 9092
	p.KafkaOptions.Topic, p.KafkaOptions.GroupID = "nyadb-kafka-shell", "nyadb-shell-unique"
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
	if s.sessions.StatusFor(p.ID) != "已连接" {
		t.Fatalf("Kafka connection failed: %s", s.sessions.Current().Error)
	}
	if !s.OpenKafkaConsole(p.ID) || s.currentTab().kind != tabMQ {
		t.Fatal("Kafka console did not open")
	}
	for i := 0; i < 200; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("Apache Kafka") || tt.HasText("Kafka") {
			break
		}
	}
	for _, label := range []string{"队列", "声明队列", "删除队列", "总分区数", "扩容分区", "发布消息", "订阅", "删除订阅", "开始实时接收"} {
		if !tt.HasText(label) {
			t.Fatalf("Kafka console missing %q", label)
		}
	}
	for i := 0; i < 2000 && s.currentTab().mq != nil && s.currentTab().mq.Busy(); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if err := tt.Click("声明队列"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("队列已声明") {
			break
		}
	}
	if !tt.HasText("队列已声明") {
		status := "<none>"
		if tab := s.currentTab(); tab != nil && tab.mq != nil {
			status = tab.mq.Status()
		}
		t.Fatalf("Kafka topic declaration did not settle, status=%q", status)
	}
	setTestInput(t, tt, "总分区数", "2")
	if err := tt.Click("扩容分区"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("分区已扩容") {
			break
		}
	}
	if !tt.HasText("分区已扩容") {
		status := "<none>"
		if tab := s.currentTab(); tab != nil && tab.mq != nil {
			status = tab.mq.Status()
		}
		t.Fatalf("Kafka partition expansion did not settle, status=%q", status)
	}
	for i := 0; i < 400; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("分区 2") {
			break
		}
	}
	if !tt.HasText("分区 2") {
		t.Fatal("Kafka console did not display expanded partition count")
	}
	if err := tt.Click("删除队列"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("队列已删除") {
			break
		}
	}
	if !tt.HasText("队列已删除") {
		t.Fatal("Kafka topic deletion did not settle")
	}
}
