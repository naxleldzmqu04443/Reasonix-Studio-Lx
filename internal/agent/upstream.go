package agent

import (
	"strings"

	"reasonix/internal/event"
)

// Keep the last identified route across responses without metadata. The
// displayed value always describes this request, including an unknown route.
type upstreamRoute struct{ current, known string }

func (r *sessionRuntime) reportUpstream(name string, sink event.Sink) {
	old := r.upstream.Load()
	var last string
	if old != nil {
		if name == old.current {
			return
		}
		// 请求被中断/失败时不带回路由（name 为空）：保留上一次认出的供应商，
		// 不要把面板清成「—」。
		if name == "" && old.known != "" {
			return
		}
		last = old.known
	} else if name == "" {
		return
	}
	next := &upstreamRoute{current: name, known: last}
	e := event.Event{Kind: event.Upstream, Text: name}
	if name != "" {
		if last != "" && !strings.EqualFold(last, name) {
			e.Detail = last
		}
		next.known = name
	}
	r.upstream.Store(next)
	sink.Emit(e)
}

// UpstreamKnown reports the last route this session was identified on, so the
// session meta can carry it across a restart.
func (a *Agent) UpstreamKnown() string {
	if a == nil {
		return ""
	}
	if r := a.sess.upstream.Load(); r != nil {
		return r.known
	}
	return ""
}
