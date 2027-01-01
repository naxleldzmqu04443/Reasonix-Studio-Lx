package agent

import (
	"context"
	"slices"

	"reasonix/internal/provider"
)

type continueResponseKey struct{}

func WithResponseContinuation(ctx context.Context) context.Context {
	return context.WithValue(ctx, continueResponseKey{}, true)
}

func isResponseContinuation(ctx context.Context) bool {
	v, _ := ctx.Value(continueResponseKey{}).(bool)
	return v
}

// InterruptedResponse returns the original user turn for a pending partial reply.
func (a *Agent) InterruptedResponse() (provider.Message, bool) {
	return a.interruptedTurn(true)
}

// PendingInterruptedTurn returns the user turn whose reply was cut off by a
// manual stop or a failed request, even when the partial reply itself carries
// no resumable record. Continue replays that turn so nobody has to retype it.
func (a *Agent) PendingInterruptedTurn() (provider.Message, bool) {
	return a.interruptedTurn(false)
}

func (a *Agent) interruptedTurn(requireResumable bool) (provider.Message, bool) {
	if a == nil || a.sess.conversation == nil {
		return provider.Message{}, false
	}
	var pending bool
	for _, m := range slices.Backward(a.sess.conversation.Snapshot()) {
		if m.LocalOnly && m.InterruptedTurn != nil && !pending {
			if !m.InterruptedTurn.Pending || (requireResumable && !m.InterruptedTurn.Resumable) {
				return provider.Message{}, false
			}
			pending = true
		}
		if m.Role == provider.RoleAssistant {
			if !pending {
				return provider.Message{}, false
			}
		}
		if m.Role == provider.RoleUser && !m.LocalOnly && IsUserAuthoredMessage(m) {
			return m, pending
		}
	}
	return provider.Message{}, false
}
