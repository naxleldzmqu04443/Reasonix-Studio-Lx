package agent

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/provider"
)

// archiveFixture builds the projection a compaction commit would archive:
// a summary covering the first n messages of msgs, fingerprinted the same way
// the real commit fingerprints it.
func archiveFixture(msgs []provider.Message, n int, body string) CompactionState {
	return CompactionState{
		SchemaVersion:     compactionStateSchemaCurrent,
		TranscriptVersion: 1,
		Projection: ContextProjection{
			Messages:          []provider.Message{{Role: provider.RoleUser, Content: body}},
			TranscriptVersion: 1,
			ProjectionVersion: 1,
			CoveredCount:      n,
			CoveredPrefixHash: coveredPrefixHash(msgs, n),
		},
		Generation: 1,
	}
}

func TestArchiveCompactionStateAppendsInOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sess.jsonl")
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "u1"},
		{Role: provider.RoleAssistant, Content: "a1"},
		{Role: provider.RoleUser, Content: "u2"},
	}
	for i, covered := range []int{1, 2, 4} {
		if err := ArchiveCompactionState(path, archiveFixture(msgs, covered, "fold")); err != nil {
			t.Fatalf("archive %d: %v", i, err)
		}
	}
	got := LoadCompactionArchives(path)
	if len(got) != 3 {
		t.Fatalf("archives = %d, want 3", len(got))
	}
	for i, want := range []int{1, 2, 4} {
		if got[i].Projection.CoveredCount != want {
			t.Fatalf("archive %d covered = %d, want %d", i, got[i].Projection.CoveredCount, want)
		}
	}
}

func TestLoadCompactionArchivesSkipsMalformedLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sess.jsonl")
	msgs := []provider.Message{{Role: provider.RoleUser, Content: "u1"}}
	if err := ArchiveCompactionState(path, archiveFixture(msgs, 1, "fold")); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(ContextArchivePath(path), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{not json}\n\n{\"projection\":{}}\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := ArchiveCompactionState(path, archiveFixture(msgs, 1, "fold-2")); err != nil {
		t.Fatal(err)
	}
	got := LoadCompactionArchives(path)
	if len(got) != 2 {
		t.Fatalf("archives = %d, want 2", len(got))
	}
	if got[1].Projection.Messages[0].Content != "fold-2" {
		t.Fatalf("second archive = %q", got[1].Projection.Messages[0].Content)
	}
}

// A rewind that lands after a fold keeps that fold: the projection covering
// fewer messages than the boundary is the one that still splices correctly.
func TestRestoreProjectionAtPicksArchiveFittingBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sess.jsonl")
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "u1"},
		{Role: provider.RoleAssistant, Content: "a1"},
		{Role: provider.RoleUser, Content: "u2"},
		{Role: provider.RoleAssistant, Content: "a2"},
		{Role: provider.RoleUser, Content: "u3"},
	}
	if err := ArchiveCompactionState(path, archiveFixture(msgs, 2, "fold-1")); err != nil {
		t.Fatal(err)
	}
	if err := ArchiveCompactionState(path, archiveFixture(msgs, 4, "fold-2")); err != nil {
		t.Fatal(err)
	}

	a := &Agent{}
	a.sess.conversation = &Session{Messages: msgs}
	a.sess.path = path

	a.RestoreProjectionAt(3)
	got := a.sess.compactionState
	if got.Projection.CoveredCount != 2 {
		t.Fatalf("covered = %d, want 2", got.Projection.CoveredCount)
	}
	if len(got.Projection.Messages) != 1 || got.Projection.Messages[0].Content != "fold-1" {
		t.Fatalf("restored fold = %+v", got.Projection.Messages)
	}
	// The restored fold plus the truncated tail is the model-visible view.
	if visible := modelVisibleFromProjection(got.Projection, msgs[:3]); len(visible) != 2 {
		t.Fatalf("visible = %d, want 1 summary + 1 tail", len(visible))
	}

	// Landing exactly on the covered boundary still fits.
	a.RestoreProjectionAt(2)
	if a.sess.compactionState.Projection.CoveredCount != 2 {
		t.Fatalf("covered = %d, want 2", a.sess.compactionState.Projection.CoveredCount)
	}
}

// A rewind that cuts into every fold has no archive to restore: the projection
// is dropped rather than left pointing at a prefix that no longer exists.
func TestRestoreProjectionAtDropsProjectionBeforeFirstFold(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sess.jsonl")
	msgs := []provider.Message{
		{Role: provider.RoleUser, Content: "u1"},
		{Role: provider.RoleAssistant, Content: "a1"},
		{Role: provider.RoleUser, Content: "u2"},
	}
	if err := ArchiveCompactionState(path, archiveFixture(msgs, 2, "fold-1")); err != nil {
		t.Fatal(err)
	}

	a := &Agent{}
	a.sess.conversation = &Session{Messages: msgs}
	a.sess.path = path
	a.sess.compactionState = archiveFixture(msgs, 2, "fold-1")

	a.RestoreProjectionAt(1)
	if len(a.sess.compactionState.Projection.Messages) != 0 {
		t.Fatalf("projection should be dropped: %+v", a.sess.compactionState.Projection)
	}
	if _, err := os.Stat(ContextStatePath(path)); !os.IsNotExist(err) {
		t.Fatalf("sidecar should be removed, stat err = %v", err)
	}
}

// An archive whose folded region was rewritten is not a fold of this
// conversation any more; the prefix hash check keeps it out.
func TestPickArchiveProjectionRejectsRewrittenPrefix(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleUser, Content: "u1"},
		{Role: provider.RoleAssistant, Content: "a1"},
		{Role: provider.RoleUser, Content: "u2"},
	}
	archives := []CompactionState{archiveFixture(msgs, 2, "fold-1")}
	fingerprint := func(m []provider.Message, n int) string { return coveredPrefixHash(m, n) }

	if _, ok := pickArchiveProjection(archives, 3, msgs, fingerprint); !ok {
		t.Fatal("matching prefix should be picked")
	}
	edited := append([]provider.Message(nil), msgs...)
	edited[1].Content = "a1-EDITED"
	if _, ok := pickArchiveProjection(archives, 3, edited, fingerprint); ok {
		t.Fatal("rewritten covered prefix must not be restored")
	}
}

// 回退到压缩点之前时，当前投影会被丢弃；丢弃前必须先存档，否则撤销回退
// 再也找不回那一份，上下文就落回完整 canonical。
func TestRestoreProjectionAtArchivesBeforeDropping(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sess.jsonl")
	msgs := []provider.Message{
		{Role: provider.RoleUser, Content: "u1"},
		{Role: provider.RoleAssistant, Content: "a1"},
		{Role: provider.RoleUser, Content: "u2"},
		{Role: provider.RoleAssistant, Content: "a2"},
		{Role: provider.RoleUser, Content: "u3"},
	}
	a := &Agent{}
	a.sess.conversation = &Session{Messages: msgs}
	a.sess.path = path
	// 一个覆盖前 4 条的投影，像旧版本压出来那样没有存档。
	a.sess.compactionState = archiveFixture(msgs, 4, "fold-live")

	// 回退到 2 条：覆盖 4 的投影不适用，被丢弃 —— 但先存了档。
	a.RestoreProjectionAt(2)
	if len(a.sess.compactionState.Projection.Messages) != 0 {
		t.Fatalf("projection should be dropped at 2: %+v", a.sess.compactionState.Projection)
	}
	if got := LoadCompactionArchives(path); len(got) != 1 || got[0].Projection.CoveredCount != 4 {
		t.Fatalf("live projection was not archived before dropping: %+v", got)
	}

	// 撤销回退：会话回到 5 条，那份投影又适用了。
	a.sess.conversation = &Session{Messages: msgs}
	a.RestoreProjectionAt(len(msgs))
	if got := a.sess.compactionState.Projection.CoveredCount; got != 4 {
		t.Fatalf("undo restored covered = %d, want 4", got)
	}
	if got := a.sess.compactionState.Projection.Messages[0].Content; got != "fold-live" {
		t.Fatalf("undo restored fold = %q", got)
	}
}

// 请求次数是会话累计量，不随回退走：恢复存档时保留当前值。
func TestRestoreProjectionAtKeepsRequestCount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sess.jsonl")
	msgs := []provider.Message{
		{Role: provider.RoleUser, Content: "u1"},
		{Role: provider.RoleAssistant, Content: "a1"},
		{Role: provider.RoleUser, Content: "u2"},
	}
	if err := ArchiveCompactionState(path, archiveFixture(msgs, 2, "fold")); err != nil {
		t.Fatal(err)
	}
	a := &Agent{}
	a.sess.conversation = &Session{Messages: msgs}
	a.sess.path = path
	a.sess.requestCount.Store(42)

	a.RestoreProjectionAt(3)
	if got := a.sess.compactionState.RequestCount; got != 42 {
		t.Fatalf("request count = %d, want 42 (session total must not rewind)", got)
	}
}

// 运行时间高水位：回退删掉后面的消息后，累计运行时间不能跟着变小。
func TestSessionRuntimeFloorNeverShrinks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sess.jsonl")
	if got := LoadSessionRuntimeFloor(path); got != 0 {
		t.Fatalf("empty floor = %d, want 0", got)
	}
	if err := SaveSessionRuntimeFloor(path, 5000); err != nil {
		t.Fatal(err)
	}
	if got := LoadSessionRuntimeFloor(path); got != 5000 {
		t.Fatalf("floor = %d, want 5000", got)
	}
	// 更低的值不能把它压回去 —— 回退后重算出来的时长往往更小。
	if err := SaveSessionRuntimeFloor(path, 1000); err != nil {
		t.Fatal(err)
	}
	if got := LoadSessionRuntimeFloor(path); got != 5000 {
		t.Fatalf("floor = %d, want 5000 after a smaller write", got)
	}
}
