package agent

import (
	"strconv"
	"strings"
	"testing"
)

// feedLoop pushes text into the detector a few bytes at a time, the way a
// provider stream arrives, and reports whether any piece triggered.
func feedLoop(d *reasoningLoopDetector, text string) bool {
	for i := 0; i < len(text); i += 7 {
		end := i + 7
		if end > len(text) {
			end = len(text)
		}
		if d.Observe(text[i:end]) {
			return true
		}
	}
	return false
}

func TestReasoningLoopDetectorIgnoresFreshReasoning(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 200; i++ {
		b.WriteString("thinking about step ")
		b.WriteString(strconv.Itoa(i))
		b.WriteString("\n")
	}
	if feedLoop(newReasoningLoopDetector(), b.String()) {
		t.Fatal("fresh reasoning must not be reported as a loop")
	}
}

func TestReasoningLoopDetectorFiresOnRepeatedLines(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 200; i++ {
		b.WriteString("same line every time\n")
	}
	if !feedLoop(newReasoningLoopDetector(), b.String()) {
		t.Fatal("a window of repeated lines must be reported as a loop")
	}
}

func TestReasoningLoopDetectorNeedsAFullWindow(t *testing.T) {
	d := newReasoningLoopDetector()
	if feedLoop(d, strings.Repeat("same\n", 20)) {
		t.Fatal("a window that is not full yet must not trigger")
	}
}

func TestReasoningLoopDetectorIgnoresOneLongLine(t *testing.T) {
	var b strings.Builder
	long := strings.Repeat("a long line of reasoning ", 25) + "\n"
	for i := 0; i < 6; i++ {
		b.WriteString(long)
	}
	if feedLoop(newReasoningLoopDetector(), b.String()) {
		t.Fatal("a handful of long lines must not be read as repetition")
	}
}

func TestReasoningLoopDetectorNeedsTwoAgreeingChecks(t *testing.T) {
	d := newReasoningLoopDetector()
	first := strings.Repeat("same line\n", 60)
	if feedLoop(d, first) {
		t.Fatal("the first agreeing check must not end the stream on its own")
	}
	if feedLoop(d, strings.Repeat("brand new reasoning line\n", 40)) {
		t.Fatal("fresh reasoning after one check must clear the verdict")
	}
}
