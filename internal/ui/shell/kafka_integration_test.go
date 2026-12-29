package shell

import (
	"context"
	"fmt"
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
	topic := fmt.Sprintf("nyadb-kafka-shell-%d", time.Now().UnixNano())
	groupID := fmt.Sprintf("nyadb-shell-%d", time.Now().UnixNano())
	p.KafkaOptions.Topic, p.KafkaOptions.GroupID = topic, groupID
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
	for _, label := range []string{"队列", "声明队列", "删除队列", "总分区数", "扩容分区", "Topic 策略", "Retention ms", "Cleanup policy", "更新 Topic 策略", "发布消息", "订阅", "创建订阅", "重置到最早", "跳过积压", "删除订阅", "开始实时接收"} {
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
	setTestInput(t, tt, "Retention ms", "60000")
	setTestInput(t, tt, "Cleanup policy", "delete")
	if err := tt.Click("更新 Topic 策略"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400; i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
		if tt.HasText("Topic 策略已更新") {
			break
		}
	}
	if !tt.HasText("Topic 策略已更新") {
		t.Fatal("Kafka topic policy update did not settle")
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
	raw, err := s.runtime.Underlying(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	kafkaSession, ok := raw.(*kafkasvc.Session)
	if !ok {
		t.Fatalf("unexpected Kafka runtime session %T", raw)
	}
	seedCtx, seedCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer seedCancel()
	for i := 0; i < 4; i++ {
		var publishErr error
		for attempt := 0; attempt < 100; attempt++ {
			publishErr = kafkaSession.Publish(seedCtx, "", topic, []byte("shell backlog"))
			if publishErr == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if publishErr != nil {
			t.Fatal(publishErr)
		}
	}
	if _, err := kafkaSession.Receive(seedCtx, topic); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("刷新"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 800 && !tt.HasText("订阅 "+groupID); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("订阅 "+groupID) || !tt.HasText("积压") {
		status := "<none>"
		if tab := s.currentTab(); tab != nil && tab.mq != nil {
			status = tab.mq.Status()
		}
		t.Fatalf("Kafka console did not display topic-filtered subscription backlog, status=%q", status)
	}
	if err := tt.Click("重置到最早"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400 && !tt.HasText("订阅游标已重置"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("订阅游标已重置") {
		t.Fatal("Kafka earliest offset reset did not settle")
	}
	if err := tt.Click("跳过积压"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400 && !tt.HasText("订阅积压已跳过"); i++ {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !tt.HasText("订阅积压已跳过") {
		t.Fatal("Kafka backlog skip did not settle")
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
