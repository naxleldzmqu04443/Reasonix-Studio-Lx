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
	if _, resumable := c.executor.InterruptedResponse(); resumable {
		return true
	}
	// 手动停止、以及不留下可续写残片的失败，同样要能接着跑：只要尾部还留着
	// 未消费的中断记录，「继续」就可用。
	_, pending := c.executor.PendingInterruptedTurn()
	return pending
}

func (c *Controller) ContinueResponse() error {
	if c.Running() {
		return ErrTurnRunning
	}
	previous, ok := c.executor.InterruptedResponse()
	if !ok {
		previous, ok = c.executor.PendingInterruptedTurn()
	}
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
