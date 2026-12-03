package dataworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/nyakang/nyadb/internal/db/contract"
	"github.com/nyakang/nyadb/internal/ui/theme"
	"github.com/nyakang/nyadb/locales"
)

type filteredCountState struct {
	observation       *contract.DataFilteredCount
	at                time.Time
	loading, stopping bool
	request           uint64
	cancel            context.CancelFunc
	results           <-chan filteredCountResult
	err, failure      string
	evidence          nativeWriteReceiptState
}
type filteredCountResult struct {
	profileID           int64
	generation, request uint64
	scope               contract.DataCountRequest
	observation         *contract.DataFilteredCount
	at                  time.Time
	err                 error
}

func (p *Panel) FilteredCount() *contract.DataFilteredCount {
	if p == nil || p.filtered.observation == nil {
		return nil
	}
	copy := *p.filtered.observation
	copy.Request = copy.Request.Clone()
	return &copy
}
func (p *Panel) FilteredCountLoading() bool { return p != nil && p.filtered.loading }
func (p *Panel) FilteredCountError() string {
	if p == nil {
		return ""
	}
	return p.filtered.err
}
func (p *Panel) FilteredCountCurrent() bool {
	if p == nil || p.filtered.observation == nil || p.countSelection == nil {
		return false
	}
	scope := p.countSelection()
	return scope != nil && reflect.DeepEqual(*scope, p.filtered.observation.Request)
}
func (s *inspectorState) filteredCountAvailable(p *Panel) bool {
	return p != nil && !p.closed && p.runtime != nil && p.runtime.Capabilities.Count && p.runtime.CountRequest != nil && p.runtime.FilteredCount != nil && p.countSelection != nil
}
func (s *inspectorState) LoadFilteredCount(p *Panel, invalidate func()) {
	if !s.connected(p) || !s.filteredCountAvailable(p) || p.filtered.loading {
		return
	}
	scope := p.countSelection()
	if scope == nil {
		return
	}
	captured := scope.Clone()
	if captured.Object.ProfileID != p.profileID || captured.Object.Name != p.table {
		return
	}
	f := &p.filtered
	f.request++
	f.err = ""
	f.stopping = false
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	f.cancel, f.loading = cancel, true
	request, profile, generation := f.request, p.profileID, s.session().Generation
	database, table, observe := p.database, p.table, p.runtime.FilteredCount
	out := make(chan filteredCountResult, 1)
	f.results = out
	go func() {
		observation, e := observe(ctx, profile, database, table, captured.Clone())
		if observation != nil {
			copy := *observation
			copy.Request = copy.Request.Clone()
			observation = &copy
		}
		out <- filteredCountResult{profile, generation, request, captured, observation, time.Now(), e}
		if invalidate != nil {
			invalidate()
		}
	}()
}

// Cancellation waits for the original executor; it never cancels a page,
// whole-table count or field request, and cannot replay a pending observation.
func (s *inspectorState) CancelFilteredCount(p *Panel) {
	if p == nil || p.closed || !p.filtered.loading {
		return
	}
	p.filtered.stopping = true
	if p.filtered.cancel != nil {
		p.filtered.cancel()
	}
}
func (s *inspectorState) closeFilteredCount(p *Panel) {
	if p.filtered.cancel != nil {
		p.filtered.cancel()
	}
	if p.filtered.evidence.Cancel != nil {
		p.filtered.evidence.Cancel()
	}
	p.filtered = filteredCountState{}
}
func consumeFilteredCount(p *Panel, session Session) {
	f := &p.filtered
	consumeDataNativeEvidence(&f.evidence)
	select {
	case r := <-f.results:
		if r.profileID != p.profileID || r.request != f.request {
			return
		}
		if f.cancel != nil {
			f.cancel()
		}
		f.cancel, f.results, f.loading = nil, nil, false
		stopped := f.stopping
		f.stopping = false
		if r.generation != session.Generation || !session.Connected {
			f.err = locales.Text("数据库会话不可用")
			return
		}
		if r.err != nil || stopped {
			if stopped || errors.Is(r.err, context.Canceled) {
				f.err = locales.Text("筛选计数已取消")
			} else {
				f.err = r.err.Error()
			}
			var failure *contract.DataReadError
			if errors.As(r.err, &failure) && failure.Object == r.scope.Object && failure.NativeJSON != "" {
				raw, _ := json.Marshal(struct {
					Request    contract.DataCountRequest
					NativeJSON string
				}{r.scope, failure.NativeJSON})
				f.failure = string(raw)
			}
			return
		}
		if r.observation == nil || r.observation.Count.Value < 0 || !reflect.DeepEqual(r.scope, r.observation.Request) {
			f.err = locales.Text("服务器返回了无效行数")
			return
		}
		f.observation, f.at, f.err = r.observation, r.at, ""
	default:
	}
}
func (s *inspectorState) filteredCountButton(c *ui.Context, p *Panel) {
	if !s.filteredCountAvailable(p) {
		return
	}
	if p.filtered.loading {
		if ui.Button(c, locales.Text("取消筛选计数")).Height(theme.RowHeight(c, theme.ControlHeight)).Disabled(p.filtered.stopping).Clicked() {
			s.CancelFilteredCount(p)
		}
	} else if ui.Button(c, locales.Text("筛选计数")).Label(locales.Text("统计当前页面的原筛选")).Height(theme.RowHeight(c, theme.ControlHeight)).Disabled(!s.connected(p) || p.countSelection() == nil).Clicked() {
		s.LoadFilteredCount(p, c.Services().Invalidate)
	}
}
func (s *inspectorState) filteredCountView(c *ui.Context, p *Panel) {
	f := &p.filtered
	palette := theme.Colors(c)
	if f.observation != nil {
		ui.Divider(c)
		label := "原筛选计数"
		if !p.FilteredCountCurrent() {
			label = "之前筛选的计数"
		}
		tableProperty(c, label, strconv.FormatInt(f.observation.Count.Value, 10))
		tableProperty(c, "计数观测时间", f.at.Local().Format("2006-01-02 15:04:05"))
		if !p.FilteredCountCurrent() {
			ui.Text(c, locales.Text("页面筛选已变化；此数值仅属于之前的原筛选。")).FontSize(theme.Font(c, 11)).TextColor(palette.Warning)
		}
		if hint := f.observation.Count.ScopeHint; hint != "" {
			ui.Text(c, locales.Text(hint)).FontSize(theme.Font(c, 11)).TextColor(palette.Muted)
		}
		if ui.Button(c, locales.Text("原筛选计数回执")).Clicked() && f.evidence.Results == nil {
			raw, _ := json.Marshal(f.observation)
			f.evidence.JSON, f.evidence.Err, f.evidence.Open = string(raw), "", true
		}
	}
	if f.loading {
		message := "正在统计原筛选…"
		if f.stopping {
			message = "正在等待原筛选计数停止…"
		}
		ui.Text(c, locales.Text(message)).FontSize(theme.Font(c, 11))
	}
	if f.err != "" {
		ui.Text(c, f.err).TextColor(palette.Error).FontSize(theme.Font(c, 11))
	}
	if f.failure != "" && ui.Button(c, locales.Text("原筛选计数失败回执")).Clicked() && f.evidence.Results == nil {
		f.evidence.JSON, f.evidence.Err, f.evidence.Open = f.failure, "", true
	}
}
