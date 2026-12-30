package agent

import (
	"bytes"
	"strings"
)

// The loop guard reads the tail of a reasoning stream in a fixed byte window
// and asks one question: how much of that window is text the model already
// wrote inside it? A model that is thinking keeps producing new lines; one
// that is stuck re-emits the same lines, and the share of repeated bytes
// climbs towards the whole window.
//
// Bytes rather than lines size the window because a line is not a unit of
// work: 300 lines of "嗯" is under a kilobyte, 300 lines of reasoning is tens
// of kilobytes. Bytes keep the window a steady slice of the context budget.
const (
	// reasoningLoopWindowBytes is the tail kept for judging — about 1k tokens.
	reasoningLoopWindowBytes = 3072
	// reasoningLoopCheckStep is how much new reasoning accumulates between two
	// judgements. Cheap enough to run at chunk boundaries, rare enough that the
	// window is not recounted per token.
	reasoningLoopCheckStep = 512
	// reasoningLoopRepeatRatio is the share of the window that must be repeated
	// lines before the stream is called stuck.
	reasoningLoopRepeatRatio = 0.65
	// reasoningLoopMinLines keeps a couple of huge lines from being read as a
	// repetition sample on their own.
	reasoningLoopMinLines = 5
	// reasoningLoopMaxLineBytes bounds the line buffer: a line longer than this
	// is treated as finished so one giant line cannot grow the buffer forever.
	reasoningLoopMaxLineBytes = 4096
)

// reasoningLoopMaxHits is how many times the guard may cut this run's reasoning
// before the turn ends. Earlier hits only inject a reminder so the model picks
// the task back up; a real user message resets the count.
const reasoningLoopMaxHits = 3

// The reminder is appended as a synthetic user turn after a cut. It says what
// happened (the stream was interrupted), keeps the task, and offers a way out,
// so the run resumes instead of silently ending.
const (
	reasoningLoopReminderZH = "[思考循环提醒] 你上一段思考可能存在重复已经写过的内容，已被中断。\n请接着完成任务，明确所有目标并说明下一步要做什么，然后直接去做。\n如果确实卡住了，换一种做法，或直接说明卡在哪里。"
	reasoningLoopReminderEN = "[reasoning loop reminder] Your previous reasoning may have repeated what you already wrote, so it was interrupted.\nContinue the task: make sure all goals are clear, state what you will do next, then do it.\nIf you are truly stuck, try a different approach, or say plainly where you are stuck."
)

// reasoningLoopReminder picks the reminder in the language of the turn's input.
func reasoningLoopReminder(input string) string {
	for _, r := range input {
		if r >= 0x4e00 && r <= 0x9fff {
			return reasoningLoopReminderZH
		}
	}
	return reasoningLoopReminderEN
}

// reasoningLoopDetector watches one reasoning stream. It reports a loop only
// after two consecutive checks agree: a single long line can fill a quarter of
// the window without meaning anything, and the second check lets new bytes
// arrive and push the ratio back down before the stream is ended.
type reasoningLoopDetector struct {
	window     []byte
	step       int
	repeatSeen bool
	fence      bool   // 当前是否在 ``` 代码块里
	line       []byte // 还没遇到换行的当前行
}

func newReasoningLoopDetector() *reasoningLoopDetector {
	return &reasoningLoopDetector{window: make([]byte, 0, reasoningLoopWindowBytes)}
}

// Observe appends a reasoning chunk and reports whether the stream is stuck.
func (d *reasoningLoopDetector) Observe(chunk string) bool {
	if d == nil || chunk == "" {
		return false
	}
	d.feed(chunk)
	d.step += len(chunk)
	if d.step < reasoningLoopCheckStep {
		return false
	}
	d.step = 0
	if !d.stuck() {
		d.repeatSeen = false
		return false
	}
	if d.repeatSeen {
		return true
	}
	d.repeatSeen = true
	return false
}

// feed 按行推进：围栏代码块里的行不写进 window，只有块外的文字才算重复
// 样本。行会跨 chunk 断开，所以没遇到换行前先缓冲。
func (d *reasoningLoopDetector) feed(chunk string) {
	d.line = append(d.line, chunk...)
	for {
		i := bytes.IndexByte(d.line, '\n')
		if i < 0 {
			break
		}
		d.emit(d.line[:i])
		d.line = d.line[i+1:]
	}
	if len(d.line) > reasoningLoopMaxLineBytes {
		d.emit(d.line)
		d.line = d.line[:0]
	}
}

// emit 判断一行是围栏、代码还是文字：围栏只翻转状态，代码行丢弃，文字进窗口。
func (d *reasoningLoopDetector) emit(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if bytes.HasPrefix(trimmed, []byte("```")) {
		d.fence = !d.fence
		return
	}
	if d.fence {
		return
	}
	d.window = append(d.window, line...)
	d.window = append(d.window, '\n')
	if len(d.window) > reasoningLoopWindowBytes {
		// Copy down instead of reslicing: reslicing would keep the grown backing
		// array alive for the rest of the stream.
		kept := len(d.window) - reasoningLoopWindowBytes
		copy(d.window, d.window[kept:])
		d.window = d.window[:reasoningLoopWindowBytes]
	}
}

// stuck reports whether the window is full and mostly made of lines that
// appear more than once inside it.
func (d *reasoningLoopDetector) stuck() bool {
	if len(d.window) < reasoningLoopWindowBytes {
		return false
	}
	lines := strings.Split(string(d.window), "\n")
	if len(lines) < reasoningLoopMinLines {
		return false
	}
	seen := make(map[string]int, len(lines))
	for _, line := range lines {
		seen[line]++
	}
	repeated := 0
	for line, n := range seen {
		if n > 1 {
			repeated += len(line) * n
		}
	}
	return float64(repeated) >= float64(len(d.window))*reasoningLoopRepeatRatio
}
