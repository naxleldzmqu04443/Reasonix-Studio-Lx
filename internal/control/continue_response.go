package control

import (
	"context"
	"errors"

	"reasonix/internal/agent"
)

var ErrNoInterruptedResponse = errors.New("there is no interrupted model response to continue")

// CanContinueResponse reports whether a failed turn left a resumable record for
// Continue to replay. The status line carries it so a reopened window knows the
// button is live without waiting for a turn to fail again.
func (c *Controller) CanContinueResponse() bool {
	if c == nil || c.Running() {
		return false
	}
	_, resumable := c.executor.InterruptedResponse()
	return resumable
}

func (c *Controller) ContinueResponse() error {
	if c.Running() {
		return ErrTurnRunning
	}
	previous, ok := c.executor.InterruptedResponse()
	if !ok {
		return ErrNoInterruptedResponse
	}
	if c.runGuardedInbox(func(ctx context.Context) error {
		return newTurnOrchestrator(c).runTurnLoopWithPreparedTurn(
			ctx,
			orchestratedTurn{raw: agent.UserMessageText(previous), synthetic: true, continueResponse: true, images: &turnImages{}},
		)
	}, nil) != turnStarted {
		return ErrTurnRunning
	}
	return nil
}
