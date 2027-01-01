package agent

import (
	"encoding/json"
	"os"
	"time"

	"reasonix/internal/fileutil"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// SessionWorkDurationMs totals the wall-clock work recorded for every run in a
// conversation. Assistant messages within one run each carry the elapsed time
// since that run began, so the maximum is the run's duration; summing every
// assistant message would count the same early seconds repeatedly.
//
// While the last run is active, its user-message timestamp advances the clock
// even when the controller is waiting for an approval or an ask response. Once
// the run settles, its final WorkDurationMs is already durable in the transcript.
func SessionWorkDurationMs(messages []provider.Message, active bool) int64 {
	return sessionWorkDurationMsAt(messages, active, time.Now())
}

type sessionDurationCache struct {
	valid      bool
	version    uint64
	completed  int64
	currentMax int64
	startedAt  int64
	inRun      bool
}

func scanSessionWorkDuration(messages []provider.Message) sessionDurationCache {
	var out sessionDurationCache
	flush := func() {
		if !out.inRun {
			return
		}
		out.completed += max(out.currentMax, 0)
	}

	for _, message := range messages {
		if message.Role == provider.RoleUser {
			// A steer is delivered inside the current run. Splitting here would add
			// the pre-steer elapsed prefix twice when the next assistant arrives.
			content := message.Content
			if hasOpenTag(content, "workspace") {
				content, _ = trimLeadingTransientBlock(content, "workspace")
			}
			if _, steer := SteerText(content); steer {
				continue
			}
			flush()
			out.inRun = true
			out.currentMax = 0
			out.startedAt = message.CreatedAt
		}
		if out.inRun && message.WorkDurationMs > out.currentMax {
			out.currentMax = message.WorkDurationMs
		}
	}
	return out
}

func (c sessionDurationCache) value(active bool, now time.Time) int64 {
	return c.completed + c.current(active, now)
}

// current is the newest run's own clock: the finished turn's recorded high
// water mark, or, while a turn is active, the wall clock since it started.
func (c sessionDurationCache) current(active bool, now time.Time) int64 {
	current := c.currentMax
	if active && c.inRun && c.startedAt > 0 {
		if elapsed := now.UnixMilli() - c.startedAt; elapsed > current {
			current = elapsed
		}
	}
	return max(current, 0)
}

func sessionWorkDurationMsAt(messages []provider.Message, active bool, now time.Time) int64 {
	return scanSessionWorkDuration(messages).value(active, now)
}

// SessionRuntimeFloor holds session totals that must not shrink when the
// transcript is rewound: the runtime total is a record of work already done,
// not a property of the messages that happen to remain.
type SessionRuntimeFloor struct {
	WorkDurationMs int64 `json:"work_duration_ms,omitempty"`
}

// LoadSessionRuntimeFloor reads the runtime floor sidecar (0 when absent).
func LoadSessionRuntimeFloor(sessionPath string) int64 {
	path := store.SessionRuntimeState(sessionPath)
	if path == "" {
		return 0
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	var f SessionRuntimeFloor
	if err := json.Unmarshal(b, &f); err != nil {
		return 0
	}
	return f.WorkDurationMs
}

// SaveSessionRuntimeFloor records a new high-water mark. It never lowers one.
func SaveSessionRuntimeFloor(sessionPath string, ms int64) error {
	path := store.SessionRuntimeState(sessionPath)
	if path == "" || ms <= 0 {
		return nil
	}
	if LoadSessionRuntimeFloor(sessionPath) >= ms {
		return nil
	}
	b, err := json.Marshal(SessionRuntimeFloor{WorkDurationMs: ms})
	if err != nil {
		return err
	}
	return fileutil.AtomicWriteFileStrict(path, append(b, '\n'), 0o644)
}

// WorkDurationMs avoids copying and rescanning a long transcript on every
// quarter-second status poll. Session.version invalidates the cached grouping
// whenever a message is appended, repaired, rewound, or compacted.
func (s *Session) WorkDurationMs(active bool) int64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.durationCache.valid || s.durationCache.version != s.version {
		s.durationCache = scanSessionWorkDuration(s.Messages)
		s.durationCache.valid = true
		s.durationCache.version = s.version
	}
	return s.durationCache.value(active, time.Now())
}

// LastRunWorkDurationMs is the newest run's own duration — WorkDurationMs sums
// every run, this one is 本次运行时长 on the phone.
func (s *Session) LastRunWorkDurationMs(active bool) int64 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.durationCache.valid || s.durationCache.version != s.version {
		s.durationCache = scanSessionWorkDuration(s.Messages)
		s.durationCache.valid = true
		s.durationCache.version = s.version
	}
	return s.durationCache.current(active, time.Now())
}
