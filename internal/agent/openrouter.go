package agent

import "reasonix/internal/provider/openrouter"

// The session supplies the transport. Model preferences are shared across panes.
func (a *Agent) OpenRouter() *openrouter.Session {
	if a == nil {
		return nil
	}
	if r := a.sess.router.Load(); r != nil {
		return r
	}
	g, ok := a.svc.prov.(openrouter.Gateway)
	if !ok {
		return nil
	}
	src := g.OpenRouterSource()
	if src == nil {
		return nil
	}
	r := openrouter.New(*src)
	if a.sess.router.CompareAndSwap(nil, r) {
		return r
	}
	return a.sess.router.Load()
}
