package ohpd

import (
	"context"
	"errors"
	"sync"

	"one-host-pilot/backend/internal/protocol"
)

var (
	errOnePanelBusy             = errors.New("1Panel dispatch or configuration change in progress")
	errOnePanelDisabled         = errors.New("1Panel plugin disabled before dispatch")
	errOnePanelDisconnected     = errors.New("1Panel host disconnected before dispatch")
	errOnePanelBindingChanged   = errors.New("1Panel binding changed before dispatch")
	errOnePanelGuardUnavailable = errors.New("1Panel dispatch conditions could not be verified")
	errOnePanelAuditBeforeWrite = errors.New("1Panel confirmation could not be recorded")
)

// onePanelDispatchGate 只协调本控制面上的绑定、开关变更与实际写入。
// 上游只读目标查询不占用锁；查询期间可以立即改绑或停用，旧请求在提交前被拦截。
// 一旦开始提交，冲突请求立即失败，避免客户端超时后后台再变更绑定或开关。
type onePanelDispatchGate struct {
	mu         sync.Mutex
	hosts      map[string]struct{}
	dispatches int
	toggling   bool
}

func (g *onePanelDispatchGate) beginHost(hostID string, dispatch bool) (release func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, busy := g.hosts[hostID]; busy || (dispatch && g.toggling) {
		return nil, false
	}
	if g.hosts == nil {
		g.hosts = make(map[string]struct{})
	}
	g.hosts[hostID] = struct{}{}
	if dispatch {
		g.dispatches++
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			delete(g.hosts, hostID)
			if dispatch {
				g.dispatches--
			}
		})
	}, true
}

func (g *onePanelDispatchGate) beginToggle() (release func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.toggling || g.dispatches != 0 {
		return nil, false
	}
	g.toggling = true
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.toggling = false
		})
	}, true
}

func (s *Server) verifyOnePanelDispatchBinding(ctx context.Context, hostID, revision string) error {
	enabled, err := s.store.IsPluginEnabled(ctx, onePanelPluginID)
	if err != nil {
		return errOnePanelGuardUnavailable
	}
	if !enabled {
		return errOnePanelDisabled
	}
	rec, err := s.store.GetPluginSetting(ctx, onePanelPluginID, hostID)
	if errors.Is(err, ErrNotFound) || (err == nil && (rec == nil || onePanelBindingRevision(hostID, rec) != revision)) {
		return errOnePanelBindingChanged
	}
	if err != nil {
		return errOnePanelGuardUnavailable
	}
	return nil
}

// 写请求可能已经离开后不能撤回。最后一次状态检查尽量贴近发出请求的时刻。
func (s *Server) verifyOnePanelDispatchHost(ctx context.Context, hostID string) error {
	if _, err := s.SweepNow(ctx); err != nil {
		return errOnePanelGuardUnavailable
	}
	host, err := s.store.GetHost(ctx, hostID, s.now().UTC())
	if errors.Is(err, ErrNotFound) || (err == nil && (host == nil || host.ProbeStatus == protocol.ProbeStatusDisconnected)) {
		return errOnePanelDisconnected
	}
	if err != nil {
		return errOnePanelGuardUnavailable
	}
	return nil
}
