package serve

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"reasonix/internal/control"
	"reasonix/internal/sessioninbox"
)

func (s *Server) registerInboxRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /inbox", s.inboxList)
	mux.HandleFunc("POST /inbox/items", s.inboxEnqueue)
	mux.HandleFunc("GET /inbox/items/{id}", s.inboxGet)
	mux.HandleFunc("PATCH /inbox/items/{id}", s.inboxUpdate)
	mux.HandleFunc("DELETE /inbox/items/{id}", s.inboxDelete)
	mux.HandleFunc("POST /inbox/move", s.inboxMove)
	mux.HandleFunc("POST /inbox/pause", s.inboxPause)
	mux.HandleFunc("POST /inbox/resume", s.inboxResume)
	mux.HandleFunc("POST /inbox/items/{id}/retry", s.inboxRetry)
	mux.HandleFunc("POST /inbox/items/{id}/refresh", s.inboxRefresh)
	mux.HandleFunc("POST /inbox/items/{id}/send-now", s.inboxSendNow)
	mux.HandleFunc("POST /inbox/send-steers-now", s.inboxSendSteersNow)
	mux.HandleFunc("POST /inbox/items/{id}/withdraw", s.inboxWithdraw)
}

func (s *Server) inboxAPI() control.SessionAPI {
	return s.ctl()
}

func writeInboxError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sessioninbox.ErrItemTooLarge):
		writeErr(w, http.StatusRequestEntityTooLarge, err) // 413
	case errors.Is(err, sessioninbox.ErrCapacityItems), errors.Is(err, sessioninbox.ErrCapacityBytes),
		errors.Is(err, sessioninbox.ErrInvalidState), errors.Is(err, sessioninbox.ErrPaused),
		errors.Is(err, sessioninbox.ErrNotFound):
		writeErr(w, http.StatusConflict, err) // 409
	case errors.Is(err, sessioninbox.ErrEmpty):
		writeErr(w, http.StatusBadRequest, err)
	default:
		writeErr(w, http.StatusInternalServerError, err)
	}
}

func (s *Server) inboxList(w http.ResponseWriter, r *http.Request) {
	_ = r
	snap := s.inboxAPI().InboxSnapshot()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(snap)
}

func (s *Server) inboxEnqueue(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Input          string `json:"input"`
		Intent         string `json:"intent"`
		IdempotencyKey string `json:"idempotencyKey"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Input) == "" {
		missingField(w, "input")
		return
	}
	intent := sessioninbox.IntentFollowup
	if strings.EqualFold(body.Intent, "steer") {
		intent = sessioninbox.IntentSteer
	}
	api := s.inboxAPI()
	if ensurer, ok := any(api).(interface{ EnsureSessionPath() }); ok {
		before := api.SessionPath()
		ensurer.EnsureSessionPath()
		// Same reason as submit: the keeper has never seen a path minted here,
		// and a controller with no authority over its session drops the work.
		if after := api.SessionPath(); after != before {
			if err := s.rebindSessionLease(after); err != nil {
				sessionInUse(w, err)
				return
			}
		}
	}
	req := control.InboxRequest{
		Intent:      intent,
		Display:     body.Input,
		Raw:         body.Input,
		Submit:      body.Input,
		Source:      "http",
		Idempotency: body.IdempotencyKey,
	}
	var rec sessioninbox.InboxReceipt
	var err error
	if intent == sessioninbox.IntentSteer {
		rec, err = api.TryEnqueueAndSteer(req)
	} else {
		rec, err = api.TryEnqueueFollowup(req)
	}
	if err != nil {
		writeInboxError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(rec)
}

func (s *Server) inboxGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	meta, env, err := s.inboxAPI().ReadInboxItem(id)
	if err != nil {
		writeInboxError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"meta": meta, "envelope": env})
}

func (s *Server) inboxUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Input string `json:"input"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Input) == "" {
		missingField(w, "input")
		return
	}
	meta, err := s.inboxAPI().UpdateInboxItem(id, body.Input, body.Input, body.Input)
	if err != nil {
		writeInboxError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(meta)
}

func (s *Server) inboxDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.inboxAPI().DeleteInboxItem(id); err != nil {
		writeInboxError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) inboxMove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		ToIndex int    `json:"toIndex"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ID == "" {
		missingField(w, "id")
		return
	}
	if err := s.inboxAPI().MoveInboxItem(body.ID, body.ToIndex); err != nil {
		writeInboxError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) inboxPause(w http.ResponseWriter, r *http.Request) {
	_ = r
	if err := s.inboxAPI().SetInboxPaused(true); err != nil {
		writeInboxError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) inboxResume(w http.ResponseWriter, r *http.Request) {
	_ = r
	if err := s.inboxAPI().SetInboxPaused(false); err != nil {
		writeInboxError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) inboxRetry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.inboxAPI().RetryInboxItem(id); err != nil {
		writeInboxError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) inboxRefresh(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.inboxAPI().RefreshInboxReferences(id); err != nil {
		writeInboxError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) inboxSendNow(w http.ResponseWriter, r *http.Request) {
	if err := s.inboxAPI().SendInboxSteerNow(r.PathValue("id")); err != nil {
		writeInboxError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) inboxSendSteersNow(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil || len(body.IDs) == 0 {
		missingField(w, "ids")
		return
	}
	if err := s.inboxAPI().SendInboxSteersNow(body.IDs); err != nil {
		writeInboxError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) inboxWithdraw(w http.ResponseWriter, r *http.Request) {
	text, err := s.inboxAPI().WithdrawInboxSteer(r.PathValue("id"))
	if err != nil {
		writeInboxError(w, err)
		return
	}
	writeJSON(w, map[string]string{"text": text})
}
