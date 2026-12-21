package control

import (
	"fmt"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/sessioninbox"
)

func steerAlreadyAdmitted(state sessioninbox.InboxState) bool {
	switch state {
	case sessioninbox.StateRunning, sessioninbox.StateSteerAccepted, sessioninbox.StateSteerConsumed:
		return true
	default:
		return false
	}
}

func (c *Controller) readSteerCandidate(st *sessioninbox.Store, id string) (sessioninbox.InboxItemMeta, sessioninbox.PromptEnvelope, error) {
	meta, env, err := st.ReadItem(id)
	if err != nil || (meta.State != sessioninbox.StateRunning && meta.State != sessioninbox.StateSteerAccepted && meta.State != sessioninbox.StateSteerConsumed) {
		return meta, env, err
	}
	recovered, err := st.RecoverOrphanedInFlightOwnedBy(c.inbox.ownsItem)
	if err != nil {
		return sessioninbox.InboxItemMeta{}, sessioninbox.PromptEnvelope{}, err
	}
	if recovered > 0 {
		sessioninbox.NoteRecovered(recovered)
	}
	return st.ReadItem(id)
}

func (c *Controller) unlockInboxSteerAdmission(dispatch *bool) {
	c.inbox.admissionMu.Unlock()
	if *dispatch {
		c.maybeDispatchInbox()
	}
}

// TrySteerInboxItem persists intent=steer (if needed) and attempts mid-turn
// admission. Rejected steers stay queued as follow-up.
//
// The agent loader only captures the item ID and re-reads the blob on consume
// so large steer bodies do not accumulate in the agent heap.
func (c *Controller) TrySteerInboxItem(id string) (sessioninbox.InboxReceipt, error) {
	return c.trySteerInboxItem(id, false)
}

func (c *Controller) SendInboxSteerNow(id string) error {
	_, err := c.trySteerInboxItem(id, true)
	return err
}

func (c *Controller) SendInboxSteersNow(ids []string) error {
	c.inbox.admissionMu.Lock()
	defer c.inbox.admissionMu.Unlock()
	st, err := c.ensureInbox()
	if err != nil {
		return err
	}
	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	selected := make(map[string]struct{}, len(wanted))
	var ordered []string
	for _, item := range st.Snapshot().Items {
		if _, ok := wanted[item.ID]; !ok || item.Source != "http" || item.Intent != sessioninbox.IntentSteer {
			continue
		}
		switch item.State {
		case sessioninbox.StateQueued, sessioninbox.StateUncertain, sessioninbox.StateSteerAccepted:
			selected[item.ID] = struct{}{}
			ordered = append(ordered, item.ID)
		}
	}
	if len(ordered) == 0 {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.rotating || !c.running || c.executor == nil {
		return sessioninbox.ErrInvalidState
	}
	for _, id := range ordered {
		c.inbox.trackAdmission(id)
		defer c.inbox.untrackAdmission(id)
	}
	active, err := c.executor.SteerItemsNow(ordered, func() ([]string, error) {
		admitted, err := st.ClaimPendingSteers(selected, "http")
		if err != nil {
			return nil, err
		}
		c.inbox.mu.Lock()
		for _, id := range admitted {
			c.inbox.trackActive(id)
			sessioninbox.NoteSteerAccepted()
		}
		c.inbox.mu.Unlock()
		return admitted, nil
	}, func(id string) (agent.SteerPayload, error) { return loadInboxSteer(st, id) })
	if !active && err == nil {
		return sessioninbox.ErrInvalidState
	}
	return err
}

func loadInboxSteer(st *sessioninbox.Store, id string) (agent.SteerPayload, error) {
	_, env, err := st.ReadItem(id)
	if err != nil {
		return agent.SteerPayload{}, err
	}
	text := firstNonEmptyStr(strings.TrimSpace(env.SubmitText), strings.TrimSpace(env.DisplayText))
	if text == "" {
		return agent.SteerPayload{}, fmt.Errorf("inbox item %s has empty body", id)
	}
	materialized, images, block, err := applyInboxReferences(env)
	if err != nil {
		return agent.SteerPayload{}, err
	}
	if block != "" {
		return agent.SteerPayload{}, fmt.Errorf("frozen reference unavailable: %s", block)
	}
	return agent.SteerPayload{Text: firstNonEmptyStr(materialized, text), DisplayText: firstNonEmptyStr(env.DisplayText, env.RawText, text), Images: images}, nil
}

func (c *Controller) trySteerInboxItem(id string, immediate bool) (sessioninbox.InboxReceipt, error) {
	c.inbox.admissionMu.Lock()
	dispatchAfterUnlock := false
	defer c.unlockInboxSteerAdmission(&dispatchAfterUnlock)
	st, err := c.ensureInbox()
	if err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	meta, _, err := c.readSteerCandidate(st, id)
	if err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	// RetryInboxItem may start this item while the frontend holds stale running=true.
	// Treat the follow-up Steer as idempotent: the current turn already owns the
	// durable body, so it must not be applied twice or reported as a false failure.
	if steerAlreadyAdmitted(meta.State) {
		if immediate && meta.State == sessioninbox.StateSteerAccepted {
			c.mu.Lock()
			if c.executor != nil {
				c.executor.InterruptForSteer(id)
			}
			c.mu.Unlock()
		}
		return sessioninbox.InboxReceipt{
			ItemID:      id,
			Disposition: sessioninbox.DispositionSteerAccepted,
			Paused:      st.Snapshot().Paused,
			Capacity:    st.Snapshot().Capacity,
			Idempotent:  true,
		}, nil
	}
	if meta.State != sessioninbox.StateQueued && meta.State != sessioninbox.StateUncertain {
		return sessioninbox.InboxReceipt{}, sessioninbox.ErrInvalidState
	}
	snapshot := st.Snapshot()
	if meta.State == sessioninbox.StateUncertain {
		if err := st.SetState(id, sessioninbox.StateQueued, ""); err != nil {
			return sessioninbox.InboxReceipt{}, err
		}
	}
	cap := snapshot.Capacity
	c.mu.Lock()
	rotating := c.rotating
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return sessioninbox.InboxReceipt{ItemID: id, Disposition: sessioninbox.DispositionRejectedClosed, Capacity: cap}, nil
	}
	if rotating {
		dispatchAfterUnlock = true
		return sessioninbox.InboxReceipt{ItemID: id, Disposition: sessioninbox.DispositionRejectedRotating, Capacity: cap}, nil
	}
	// Capture only the store pointer + item id. Load body from disk at consume.
	loader := func() (agent.SteerPayload, error) { return loadInboxSteer(st, id) }
	// Persist the admission boundary before exposing the loader to the agent.
	// Holding c.mu for the short in-memory enqueue serializes active tracking
	// with finishGuardedTurn, so TurnDone cannot overtake an accepted steer.
	c.inbox.trackAdmission(id)
	defer c.inbox.untrackAdmission(id)
	if err := st.SetState(id, sessioninbox.StateSteerAccepted, ""); err != nil {
		return sessioninbox.InboxReceipt{}, err
	}
	c.mu.Lock()
	accepted := false
	if !c.closed && !c.rotating && c.running && c.executor != nil {
		if immediate {
			accepted = c.executor.SteerItemNow(id, loader)
		} else {
			accepted = c.executor.SteerItem(id, loader)
		}
	}
	if accepted {
		c.inbox.mu.Lock()
		c.inbox.trackActive(id)
		c.inbox.mu.Unlock()
	}
	c.mu.Unlock()
	if accepted {
		sessioninbox.NoteSteerAccepted()
		return sessioninbox.InboxReceipt{
			ItemID:      id,
			Disposition: sessioninbox.DispositionSteerAccepted,
			Paused:      st.Snapshot().Paused,
			Capacity:    cap,
		}, nil
	}
	// Rejected: keep as follow-up.
	if err := st.SetState(id, sessioninbox.StateQueued, ""); err != nil {
		_ = st.ForcePause(true, 1)
		return sessioninbox.InboxReceipt{}, err
	}
	if meta.Source != "http" {
		if err := st.ConvertIntent(id, sessioninbox.IntentFollowup); err != nil {
			return sessioninbox.InboxReceipt{}, err
		}
	}
	sessioninbox.NoteSteerRejected()
	dispatchAfterUnlock = true
	return sessioninbox.InboxReceipt{
		ItemID:      id,
		Disposition: sessioninbox.DispositionQueuedFollowup,
		Paused:      st.Snapshot().Paused,
		Capacity:    cap,
	}, nil
}

func (c *Controller) WithdrawInboxSteer(id string) (string, error) {
	c.inbox.admissionMu.Lock()
	dispatch := false
	defer c.unlockInboxSteerAdmission(&dispatch)
	st, err := c.ensureInbox()
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	executor := c.executor
	c.mu.Unlock()
	if executor != nil {
		var env sessioninbox.PromptEnvelope
		withdrawn, err := executor.WithdrawSteer(id, func() error {
			var storeErr error
			env, storeErr = st.WithdrawSteer(id, true)
			if storeErr == nil {
				c.inbox.mu.Lock()
				c.inbox.untrackActive(id)
				c.inbox.mu.Unlock()
			}
			return storeErr
		})
		if err != nil || withdrawn {
			dispatch = withdrawn
			return firstNonEmptyStr(env.DisplayText, env.RawText, env.SubmitText), err
		}
	}
	env, err := st.WithdrawSteer(id, false)
	dispatch = err == nil
	return firstNonEmptyStr(env.DisplayText, env.RawText, env.SubmitText), err
}
