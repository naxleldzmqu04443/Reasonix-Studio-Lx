package main

import (
	"strings"

	"reasonix/internal/notify"
)

// NotifyCompletion is deliberately called by the reader, not directly by the
// event sink: only the reader knows whether this exact conversation is already
// visible. That prevents the common nuisance notification for work the user is
// actively watching finish.
func (a *App) NotifyCompletion(title string) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "会话"
	}
	_ = notify.NewPlatformSender().Send(notify.Message{Title: "Reasonix Studio", Body: title + " 已完成"})
}

// NotifyAsk mirrors NotifyCompletion for a turn that is waiting on the reader
// instead of having finished: the same visibility rule decides whether it is
// worth interrupting.
func (a *App) NotifyAsk(title string) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "会话"
	}
	_ = notify.NewPlatformSender().Send(notify.Message{Title: "Reasonix Studio", Body: title + " 需要你决定"})
}

func (a *App) SetUnreadCount(count int) error {
	if count < 0 {
		count = 0
	}
	if count > 99 {
		count = 99
	}
	a.mu.Lock()
	icon := a.icon
	a.mu.Unlock()
	if icon != nil {
		icon.setAttention(count > 0, count)
	}
	return setTaskbarUnreadCount(count)
}
