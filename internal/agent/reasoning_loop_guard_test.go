package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// loopingReasoningChunks is a stream that keeps re-emitting the same lines:
// the shape the guard exists to stop.
func loopingReasoningChunks() []provider.Chunk {
	chunks := make([]provider.Chunk, 0, 220)
	for i := 0; i < 200; i++ {
		chunks = append(chunks, provider.Chunk{Type: provider.ChunkReasoning, Text: "same line every time\n"})
	}
	return append(chunks, provider.Chunk{Type: provider.ChunkDone})
}

// 第 3 次命中才停：前两次只是提醒模型接着做。
func TestReasoningLoopGuardEndsRepeatingStream(t *testing.T) {
	prov := testutil.NewMock("m",
		testutil.Turn{Chunks: loopingReasoningChunks()},
		testutil.Turn{Chunks: loopingReasoningChunks()},
		testutil.Turn{Chunks: loopingReasoningChunks()})
	a := New(prov, tool.NewRegistry(), NewSession(""), Options{ReasoningLoopGuard: true}, event.Discard)
	err := a.Run(context.Background(), "go")
	if !errors.Is(err, errReasoningLoopDetected) {
		t.Fatalf("Run err = %v, want errReasoningLoopDetected", err)
	}
}

// 前两次命中注入提醒并继续，模型给出最终回答就正常结束。
func TestReasoningLoopGuardRemindsBeforeEnding(t *testing.T) {
	prov := testutil.NewMock("m",
		testutil.Turn{Chunks: loopingReasoningChunks()},
		testutil.Turn{Chunks: loopingReasoningChunks()},
		testutil.Turn{Text: "done"})
	a := New(prov, tool.NewRegistry(), NewSession(""), Options{ReasoningLoopGuard: true}, event.Discard)
	if err := a.Run(context.Background(), "继续任务"); err != nil {
		t.Fatalf("Run err = %v, want nil after the reminders", err)
	}
	reminded := 0
	for _, m := range a.sess.conversation.Snapshot() {
		if m.Role == provider.RoleUser && strings.HasPrefix(m.Content, "[思考循环提醒]") {
			reminded++
		}
	}
	if reminded != 2 {
		t.Fatalf("reminder messages = %d, want 2", reminded)
	}
}

// 提醒本身不算用户消息：IsUserAuthoredMessage 必须跳过它，否则它会被当成
// 用户的新消息。
func TestReasoningLoopReminderIsSynthetic(t *testing.T) {
	msg := provider.Message{Role: provider.RoleUser, Content: reasoningLoopReminder("中文输入")}
	if IsUserAuthoredMessage(msg) {
		t.Fatalf("reminder must not count as a user-authored message")
	}
	if !strings.HasPrefix(msg.Content, "[思考循环提醒]") {
		t.Fatalf("reminder = %q, want the Chinese text", msg.Content)
	}
	if !strings.HasPrefix(reasoningLoopReminder("plain english input"), "[reasoning loop reminder]") {
		t.Fatalf("English input must get the English reminder")
	}
}

// 每次 Run 都是新的用户请求：计数从零开始，上一次的命中不会累积。
func TestReasoningLoopGuardResetsPerRun(t *testing.T) {
	prov := testutil.NewMock("m",
		testutil.Turn{Chunks: loopingReasoningChunks()}, testutil.Turn{Chunks: loopingReasoningChunks()}, testutil.Turn{Text: "first done"},
		testutil.Turn{Chunks: loopingReasoningChunks()}, testutil.Turn{Text: "second done"})
	a := New(prov, tool.NewRegistry(), NewSession(""), Options{ReasoningLoopGuard: true}, event.Discard)
	if err := a.Run(context.Background(), "one"); err != nil {
		t.Fatalf("first Run err = %v, want nil", err)
	}
	if err := a.Run(context.Background(), "two"); err != nil {
		t.Fatalf("second Run err = %v, want nil", err)
	}
}

func TestReasoningLoopGuardOffKeepsStreamUnbounded(t *testing.T) {
	prov := testutil.NewMock("m", testutil.Turn{Chunks: loopingReasoningChunks()}, testutil.Turn{Text: "done"})
	a := New(prov, tool.NewRegistry(), NewSession(""), Options{}, event.Discard)
	if err := a.Run(context.Background(), "go"); err != nil {
		t.Fatalf("Run err = %v, want nil with the guard off", err)
	}
}
