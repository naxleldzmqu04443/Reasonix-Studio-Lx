package control

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/checkpoint"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/tool"
)

type steerRewindProvider struct {
	requests chan struct{}
}

func (p *steerRewindProvider) Name() string { return "steer-rewind" }

func (p *steerRewindProvider) Stream(ctx context.Context, _ provider.Request) (<-chan provider.Chunk, error) {
	ch := make(chan provider.Chunk)
	p.requests <- struct{}{}
	go func() {
		<-ctx.Done()
		close(ch)
	}()
	return ch, nil
}

func TestSteerRewindAfterCancellationAndReload(t *testing.T) {
	for _, tc := range []struct {
		name         string
		scope        RewindScope
		files        bool
		conversation bool
	}{
		{"conversation", RewindConversation, false, true},
		{"code", RewindCode, true, false},
		{"both", RewindBoth, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "session.jsonl")
			file := filepath.Join(dir, "tracked.txt")
			if err := os.WriteFile(file, []byte("original"), 0o644); err != nil {
				t.Fatal(err)
			}
			prov := &steerRewindProvider{requests: make(chan struct{}, 2)}
			exec := agent.New(prov, tool.NewRegistry(), agent.NewSession("sys"), agent.Options{}, event.Discard)
			sink, done, _ := collectSink()
			c := New(Options{Runner: exec, Executor: exec, Sink: sink, SessionDir: dir, SessionPath: path, WorkspaceRoot: dir})
			defer c.Close()
			waitRequest := func() {
				t.Helper()
				select {
				case <-prov.requests:
				case <-time.After(5 * time.Second):
					t.Fatal("model request did not start")
				}
			}
			write := func(value string) {
				t.Helper()
				c.mutationObserver.BeforeMutation("tracked.txt", "write_file", checkpoint.CaptureBeforeMutation)
				if err := os.WriteFile(file, []byte(value), 0o644); err != nil {
					t.Fatal(err)
				}
				c.mutationObserver.AfterMutation("tracked.txt", "write_file")
			}

			c.Submit("original task")
			waitRequest()
			write("before steer")
			receipt, err := c.EnqueueInbox(InboxRequest{Intent: sessioninbox.IntentSteer, Source: "http", Submit: "new guidance"})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.SendInboxSteerNow(receipt.ItemID); err != nil {
				t.Fatal(err)
			}
			waitRequest()
			write("after steer")
			c.Cancel()
			waitForDoneWithin(t, done, 10*time.Second)
			waitIdleAdmission(t, c)

			loaded, err := agent.LoadSession(path)
			if err != nil {
				t.Fatal(err)
			}
			c.Resume(loaded, path)
			history := c.History()
			index := -1
			for i, message := range history {
				if message.SteerCheckpoint != nil && *message.SteerCheckpoint == 1 {
					index = i
					if message.RawContent != "new guidance" {
						t.Fatalf("restored guidance = %q", message.RawContent)
					}
				}
			}
			if index < 0 || c.CheckpointTurnsByMessageIndex()[index] != 1 {
				t.Fatal("cancel/reload lost the steer boundary")
			}
			plan, err := c.PrepareRewind(1, tc.scope)
			if err != nil {
				t.Fatal(err)
			}
			if tc.files && !plan.CanFiles || tc.conversation && !plan.CanConversation {
				t.Fatalf("scope unavailable: %+v", plan)
			}
			result, err := c.CommitRewind(plan.PlanID)
			if err != nil || !result.OK {
				t.Fatalf("rewind = %+v, %v", result, err)
			}
			wantFile := "after steer"
			if tc.files {
				wantFile = "before steer"
			}
			if got := string(mustReadFile(t, file)); got != wantFile {
				t.Fatalf("file = %q, want %q", got, wantFile)
			}
			if tc.conversation {
				if got := c.History(); len(got) != index {
					t.Fatalf("conversation length = %d, want %d", len(got), index)
				}
				if !c.CheckpointHasBoundary(0) || c.CheckpointHasBoundary(1) {
					t.Fatal("rewind failed to preserve the earlier checkpoint")
				}
			} else if !c.CheckpointHasBoundary(1) {
				t.Fatal("code-only rewind removed the conversation checkpoint")
			}
		})
	}
}

func TestSyntheticCancellationPreservesAndRelocatesSteerCheckpoint(t *testing.T) {
	dir := t.TempDir()
	session := agent.NewSession("sys")
	exec := agent.New(nil, tool.NewRegistry(), session, agent.Options{}, event.Discard)
	c := New(Options{Executor: exec, Runner: exec, SessionDir: dir, SessionPath: filepath.Join(dir, "s.jsonl"), WorkspaceRoot: dir})
	defer c.Close()
	c.beginCheckpoint(context.Background(), "initial")
	session.Add(provider.Message{Role: provider.RoleUser, Content: "initial"})
	synthetic := session.Len()
	session.Add(provider.Message{Role: provider.RoleUser, Content: "Goal continuation"})
	session.Add(provider.Message{Role: provider.RoleUser, Content: agent.HostNoticePrefix + "\ninternal guidance"})
	point := c.beginSteerCheckpoint(session, "user guidance")
	if point == nil || *point != 1 {
		t.Fatalf("steer checkpoint = %v", point)
	}
	original := session.Len()
	session.Add(provider.Message{Role: provider.RoleUser, Content: agent.MidTurnSteerPrefix + "\nuser guidance", RawContent: "user guidance", SteerCheckpoint: point})
	c.stripTurnMessagesAfter(synthetic)
	index, ok := c.checkpointBoundary(*point)
	if !ok || index != original-1 || c.CheckpointTurnsByMessageIndex()[index] != *point {
		t.Fatalf("relocated checkpoint = %d, %t; original = %d", index, ok, original)
	}
}
