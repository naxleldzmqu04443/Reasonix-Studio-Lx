package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"reasonix/internal/tool"
)

type steerDelivery uint8

const (
	steerReady steerDelivery = iota
	steerImmediate
)

var errSteerInterrupted = errors.New("interrupted by new user guidance")

const steerSkippedTool = "skipped: new user guidance arrived before execution; this tool was not run. Re-evaluate the guidance before choosing the next action."

type steerOperation struct{ cancel context.CancelCauseFunc }

func (a *Agent) hasReadySteerLocked(immediateOnly bool) bool {
	return slices.ContainsFunc(a.steerQueue, func(e steerEntry) bool {
		return e.delivery == steerImmediate || (!immediateOnly && e.delivery == steerReady)
	})
}

func (a *Agent) hasReadySteer() bool {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	return a.hasReadySteerLocked(false)
}

// WithdrawSteer takes the same lock as consumption through the durable commit.
// If the commit fails, the pending entry remains available for delivery.
func (a *Agent) WithdrawSteer(id string, persist func() error) (bool, error) {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	i := slices.IndexFunc(a.steerQueue, func(e steerEntry) bool { return e.itemID == id })
	if id == "" || i < 0 {
		return false, nil
	}
	if err := persist(); err != nil {
		return false, err
	}
	a.steerQueue = slices.Delete(a.steerQueue, i, i+1)
	a.steerConsumed = len(a.steerQueue) == 0
	return true, nil
}

func (a *Agent) InterruptForSteer(id string) bool {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	for i := range a.steerQueue {
		entry := &a.steerQueue[i]
		if entry.itemID != id {
			continue
		}
		entry.delivery = steerImmediate
		a.interruptSteerOperationsLocked()
		return true
	}
	return false
}

func (a *Agent) SteerItemNow(id string, load func() (SteerPayload, error)) bool {
	return a.queueSteer(steerEntry{itemID: id, load: load, delivery: steerImmediate})
}

// SteerItemsNow publishes the entire batch before the running operation can
// resume or the agent can consume any item from it.
func (a *Agent) SteerItemsNow(ids []string, admit func() ([]string, error), load func(string) (SteerPayload, error)) (bool, error) {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if !a.steerRunActive {
		return false, nil
	}
	added, err := admit()
	if err != nil {
		return false, err
	}
	for _, id := range added {
		a.steerQueue = append(a.steerQueue, steerEntry{itemID: id, load: func() (SteerPayload, error) { return load(id) }})
	}
	entries := make(map[string]steerEntry, len(ids))
	var positions []int
	interrupt := false
	for index, entry := range a.steerQueue {
		if !slices.Contains(ids, entry.itemID) {
			continue
		}
		interrupt = interrupt || entry.delivery != steerImmediate
		entry.delivery = steerImmediate
		entries[entry.itemID] = entry
		positions = append(positions, index)
	}
	for _, id := range ids {
		if entry, ok := entries[id]; ok {
			a.steerQueue[positions[0]] = entry
			positions = positions[1:]
			delete(entries, id)
		}
	}
	if interrupt {
		a.steerConsumed = false
		a.interruptSteerOperationsLocked()
	}
	return true, nil
}

func (a *Agent) interruptSteerOperationsLocked() {
	for op := range a.steerOperations {
		op.cancel(errSteerInterrupted)
	}
}

// Admission shares the queue lock so guidance accepted first wins over a tool
// that has yet to start. Only opt-in operations receive a cancellable child.
func (a *Agent) beginSteerOperation(ctx context.Context, sampling, interruptible bool) (context.Context, func() bool, bool) {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if a.hasReadySteerLocked(sampling) {
		return ctx, func() bool { return true }, false
	}
	if !interruptible {
		return ctx, func() bool { return false }, true
	}
	child, cancel := context.WithCancelCause(ctx)
	op := &steerOperation{cancel: cancel}
	if a.steerOperations == nil {
		a.steerOperations = make(map[*steerOperation]struct{})
	}
	a.steerOperations[op] = struct{}{}
	return child, func() bool {
		a.steerMu.Lock()
		delete(a.steerOperations, op)
		interrupted := errors.Is(context.Cause(child), errSteerInterrupted)
		cancel(nil)
		a.steerMu.Unlock()
		return interrupted
	}, true
}

func steerCanInterruptTool(name string, args string) bool {
	switch name {
	case "wait":
		return true
	case "bash":
		var options struct {
			Background bool `json:"run_in_background"`
			Preserve   bool `json:"preserve_background_processes"`
		}
		return json.Unmarshal([]byte(args), &options) == nil && !options.Background && !options.Preserve
	default:
		return false
	}
}

func steerSkippedOutcome(target tool.Tool, args json.RawMessage) toolOutcome {
	return toolOutcome{output: steerSkippedTool, execution: shellRefusal(target, args, tool.ShellPhaseCancellation)}
}

func (a *Agent) executeSteerAware(ctx context.Context, plan *toolCallPlan) toolOutcome {
	name := plan.runTool.Name()
	child, finish, start := a.beginSteerOperation(plan.cctx, false, steerCanInterruptTool(name, string(plan.runArgs)))
	if !start {
		return steerSkippedOutcome(plan.runTool, plan.runArgs)
	}
	defer finish()
	plan.cctx = child
	out := a.finishToolExecution(ctx, plan)
	if errors.Is(context.Cause(child), errSteerInterrupted) {
		note := "Interrupted by user guidance."
		if name == "wait" {
			note = "Stopped waiting to apply user guidance. Background jobs continue running."
		}
		out.output = note + "\n" + out.output
	}
	return out
}
