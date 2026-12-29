package mqworkspace

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/ui/theme"
)

type fakeProvider struct {
	declared, deleted, purged, declaredExchanges, deletedExchanges, bound, unbound, published int
}

type emptyProvider struct{ refreshes atomic.Int32 }

func (p *emptyProvider) Queues(context.Context) ([]Queue, error) {
	p.refreshes.Add(1)
	return []Queue{}, nil
}
func (p *emptyProvider) Exchanges(context.Context) ([]Exchange, error)         { return []Exchange{}, nil }
func (p *emptyProvider) DeclareQueue(context.Context, string) error            { return nil }
func (p *emptyProvider) Publish(context.Context, string, string, []byte) error { return nil }
func (p *emptyProvider) Receive(ctx context.Context, _ string) (Message, error) {
	<-ctx.Done()
	return Message{}, ctx.Err()
}

func (f *fakeProvider) Queues(context.Context) ([]Queue, error) {
	return []Queue{{Name: "nyadb", Messages: 1}}, nil
}
func (f *fakeProvider) Exchanges(context.Context) ([]Exchange, error) {
	return []Exchange{{Name: "", Type: "direct"}}, nil
}
func (f *fakeProvider) DeclareQueue(context.Context, string) error { f.declared++; return nil }
func (f *fakeProvider) DeleteQueue(context.Context, string) error  { f.deleted++; return nil }
func (f *fakeProvider) PurgeQueue(context.Context, string) error   { f.purged++; return nil }
func (f *fakeProvider) DeclareExchange(context.Context, string, string) error {
	f.declaredExchanges++
	return nil
}
func (f *fakeProvider) DeleteExchange(context.Context, string) error {
	f.deletedExchanges++
	return nil
}
func (f *fakeProvider) BindQueue(context.Context, string, string, string) error {
	f.bound++
	return nil
}
func (f *fakeProvider) UnbindQueue(context.Context, string, string, string) error {
	f.unbound++
	return nil
}
func (f *fakeProvider) Publish(context.Context, string, string, []byte) error {
	f.published++
	return nil
}
func (f *fakeProvider) Receive(ctx context.Context, _ string) (Message, error) {
	<-ctx.Done()
	return Message{}, ctx.Err()
}

func TestRabbitMQWorkspaceLoadsManagementAndRendersControls(t *testing.T) {
	fake := &fakeProvider{}
	d, err := Open(7, Dependencies{ProviderFor: func(int64) (Provider, error) { return fake, nil }, ProfileName: func(int64) string { return "broker" }})
	if err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); d.View(c) }, 900, 600)
	for i := 0; i < 20 && len(d.queues) == 0; i++ {
		tt.Frame()
		tt.Advance(time.Millisecond)
	}
	for _, label := range []string{"队列", "声明队列", "删除队列", "清除积压", "声明 Exchange", "删除 Exchange", "绑定队列", "解除绑定", "发布消息", "刷新", "开始实时接收", "队列 nyadb", "Exchange"} {
		if !tt.HasText(label) {
			t.Fatalf("missing %q", label)
		}
	}
	d.Close()
}

func TestEmptyWorkspaceDoesNotRefreshEveryFrame(t *testing.T) {
	provider := &emptyProvider{}
	d, err := Open(8, Dependencies{ProviderFor: func(int64) (Provider, error) { return provider, nil }})
	if err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(func(c *ui.Context) { theme.Apply(c); d.View(c) }, 900, 600)
	for i := 0; i < 30; i++ {
		tt.Frame()
		tt.Advance(time.Millisecond)
	}
	if got := provider.refreshes.Load(); got > 2 {
		t.Fatalf("empty workspace refreshed repeatedly: %d", got)
	}
	d.Close()
}
