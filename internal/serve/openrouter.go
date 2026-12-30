package serve

import (
	"encoding/json"
	"net/http"

	"reasonix/internal/control"
	"reasonix/internal/provider/openrouter"
)

func (s *Server) routerSession() *openrouter.Session {
	if ctl, ok := s.ctl().(*control.Controller); ok {
		return ctl.Executor().OpenRouter()
	}
	return nil
}

func (s *Server) openRouterRoutes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPost {
		s.bindMu.Lock()
		defer s.bindMu.Unlock()
	}
	session := s.routerSession()
	if session == nil {
		writeJSONStatus(w, 409, map[string]string{"error": "当前模型不使用 OpenRouter"})
		return
	}
	var result any
	var err error
	if r.Method == http.MethodGet && r.URL.Query().Has("warm") {
		err = session.Warm(r.Context())
		result = struct{}{}
	} else if r.Method == http.MethodPost {
		var body struct {
			Order   []string
			Version string
			Scope   string
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768)).Decode(&body) != nil || body.Order == nil {
			writeJSONStatus(w, 400, map[string]string{"error": "路由参数无效"})
			return
		}
		result, err = session.SelectScope(body.Version, body.Order, body.Scope)
	} else if q := r.URL.Query(); q.Has("history") {
		result, err = session.History(r.Context(), q.Get("version"), q.Get("history"))
	} else {
		result, err = session.List(r.Context(), r.URL.Query().Get("refresh") == "1")
	}
	if err != nil {
		writeJSONStatus(w, 409, map[string]string{"error": err.Error()})
		return
	}
	if s.routerSession() != session {
		writeJSONStatus(w, 409, map[string]string{"error": "会话已切换"})
		return
	}
	writeJSON(w, result)
}
