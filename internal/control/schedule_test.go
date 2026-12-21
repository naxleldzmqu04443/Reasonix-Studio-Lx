package control

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/tool"
)

func TestSchedulePersistsAndDisabledManagerPausesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	after := int64(60)
	m := newScheduleManager(true, nil)
	m.rebind(path)
	created, err := m.create(tool.ScheduleCreateRequest{Prompt: "stretch", AfterSeconds: &after})
	if err != nil {
		t.Fatal(err)
	}
	m.close()

	paused := newScheduleManager(false, nil)
	paused.rebind(path)
	got := paused.snapshot()
	if got.Enabled || len(got.Items) != 1 || got.Items[0].ID != created.ID {
		t.Fatalf("paused snapshot = %+v", got)
	}
	if _, err := paused.create(tool.ScheduleCreateRequest{Prompt: "no", AfterSeconds: &after}); !errors.Is(err, tool.ErrScheduleDisabled) {
		t.Fatalf("disabled create error = %v", err)
	}
	paused.close()
}

func TestScheduleFireDeliversAndRemovesOneShot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	delivered := make(chan tool.ScheduleEntry, 1)
	m := newScheduleManager(true, func(_ string, entry tool.ScheduleEntry, _ time.Time) error {
		delivered <- entry
		return nil
	})
	m.rebind(path)
	after := int64(60)
	created, err := m.create(tool.ScheduleCreateRequest{Prompt: "tea", AfterSeconds: &after})
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.stopTimerLocked()
	m.items[0].NextAt = time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano)
	if err := m.saveLocked(); err != nil {
		t.Fatal(err)
	}
	m.mu.Unlock()
	m.fire()
	select {
	case got := <-delivered:
		if got.ID != created.ID {
			t.Fatalf("delivered %q, want %q", got.ID, created.ID)
		}
	default:
		t.Fatal("timer was not delivered")
	}
	if got := m.snapshot(); len(got.Items) != 0 {
		t.Fatalf("items after fire = %+v", got.Items)
	}
	m.close()
}

func TestScheduleRejectsAmbiguousAndShortRecurringRequests(t *testing.T) {
	m := newScheduleManager(true, nil)
	m.rebind(filepath.Join(t.TempDir(), "session.jsonl"))
	after, every := int64(10), int64(299)
	if _, err := m.create(tool.ScheduleCreateRequest{Prompt: "x", AfterSeconds: &after, EverySeconds: &every}); err == nil {
		t.Fatal("ambiguous schedule should fail")
	}
	if _, err := m.create(tool.ScheduleCreateRequest{Prompt: "x", EverySeconds: &every}); err == nil {
		t.Fatal("short recurring schedule should fail")
	}
	m.close()
}

func TestEmptyScheduleSnapshotUsesJSONArray(t *testing.T) {
	m := newScheduleManager(true, nil)
	m.rebind(filepath.Join(t.TempDir(), "session.jsonl"))
	if got := m.snapshot(); got.Items == nil {
		t.Fatal("empty timer list must encode as [] rather than null")
	}
	m.close()
}

func TestScheduleRuntimeCountsOnlyIdleTimerTime(t *testing.T) {
	m := newScheduleManager(true, nil)
	m.rebind(filepath.Join(t.TempDir(), "session.jsonl"))
	m.setForegroundActive(true)
	after := int64(60)
	if _, err := m.create(tool.ScheduleCreateRequest{Prompt: "tea", AfterSeconds: &after}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	if got := m.idleWorkDuration(); got != 0 {
		t.Fatalf("foreground overlap counted as timer work: %dms", got)
	}
	m.setForegroundActive(false)
	time.Sleep(20 * time.Millisecond)
	if got := m.idleWorkDuration(); got < 10 {
		t.Fatalf("idle timer work = %dms, want it to advance", got)
	}
	m.setForegroundActive(true)
	paused := m.idleWorkDuration()
	time.Sleep(15 * time.Millisecond)
	if got := m.idleWorkDuration(); got > paused+5 {
		t.Fatalf("timer work advanced during foreground: before=%d after=%d", paused, got)
	}
	m.close()
}

func TestScheduleRuntimePersistsAfterLastTimerStops(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	m := newScheduleManager(true, nil)
	m.rebind(path)
	after := int64(60)
	created, err := m.create(tool.ScheduleCreateRequest{Prompt: "tea", AfterSeconds: &after})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if err := m.delete(created.ID); err != nil {
		t.Fatal(err)
	}
	want := m.idleWorkDuration()
	m.close()

	reloaded := newScheduleManager(true, nil)
	reloaded.rebind(path)
	if got := reloaded.idleWorkDuration(); got != want {
		t.Fatalf("reloaded timer work = %dms, want %dms", got, want)
	}
	reloaded.close()
}

func TestSessionRuntimeCountsBackgroundWorkAfterForegroundFinishes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	manager := jobs.NewManager(event.Discard)
	defer manager.Close()
	sessionID := agent.BranchID(path)
	manager.SetActiveSessionPath(sessionID, path)
	m := newScheduleManager(false, nil)
	m.jobWatch.manager = manager
	m.rebind(path)
	defer m.close()
	m.setForegroundActive(true)
	release := make(chan struct{})
	job := manager.StartForSession(sessionID, "bash", "test", func(ctx context.Context, _ io.Writer) (string, error) {
		select {
		case <-release:
			return "", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	time.Sleep(15 * time.Millisecond)
	if got := m.idleWorkDuration(); got != 0 {
		t.Fatalf("background work counted during foreground: %dms", got)
	}
	m.setForegroundActive(false)
	time.Sleep(20 * time.Millisecond)
	if got := m.idleWorkDuration(); got < 10 {
		t.Fatalf("background-only work did not advance: %dms", got)
	}
	close(release)
	manager.WaitForSession(context.Background(), sessionID, []string{job.ID}, 1)
	deadline := time.Now().Add(time.Second)
	for manager.HasUnfinishedForSession(sessionID) {
		if time.Now().After(deadline) {
			t.Fatal("background job did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	want := m.idleWorkDuration()
	time.Sleep(15 * time.Millisecond)
	if got := m.idleWorkDuration(); got != want {
		t.Fatalf("runtime continued after the last background job: %dms -> %dms", want, got)
	}
	reloaded := newScheduleManager(false, nil)
	reloaded.rebind(path)
	defer reloaded.close()
	if got := reloaded.idleWorkDuration(); got != want {
		t.Fatalf("reloaded background work = %dms, want %dms", got, want)
	}
}
