package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

type pausedSteerProvider struct {
	*testutil.MockProvider
	started chan struct{}
}

func (p *pausedSteerProvider) Stream(ctx context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	select {
	case <-p.started:
		return p.MockProvider.Stream(ctx, req)
	default:
	}
	out := make(chan provider.Chunk)
	go func() {
		defer close(out)
		select {
		case out <- provider.Chunk{Type: provider.ChunkReasoning, Text: "unfinished old thinking"}:
			close(p.started)
		case <-ctx.Done():
			return
		}
		<-ctx.Done()
	}()
	return out, nil
}

func TestImmediateSteerReplacesIncompleteSampling(t *testing.T) {
	mock := testutil.NewMock("m", testutil.Turn{Text: "new plan"})
	prov := &pausedSteerProvider{MockProvider: mock, started: make(chan struct{})}
	a := New(prov, tool.NewRegistry(), NewSession(""), Options{}, event.Discard)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, "original plan") }()
	select {
	case <-prov.started:
	case <-ctx.Done():
		t.Fatal("provider did not start")
	}
	if !a.Steer("first correction") || !a.SteerItemNow("two", func() (SteerPayload, error) {
		return SteerPayload{Text: "second correction"}, nil
	}) {
		t.Fatal("guidance was not accepted")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	req := mock.LastRequest()
	if req == nil {
		t.Fatal("no replacement request")
	}
	var steers []string
	for _, m := range req.Messages {
		if strings.Contains(m.Content+m.ReasoningContent, "unfinished old thinking") {
			t.Fatal("unfinished reasoning reached the provider")
		}
		if text, ok := SteerText(m.Content); ok {
			steers = append(steers, text)
		}
	}
	if got := strings.Join(steers, ","); got != "first correction,second correction" {
		t.Fatalf("replacement request steers = %q", got)
	}
}

type steerBoundaryTool struct {
	name    string
	started chan struct{}
	release chan struct{}
}

func (t *steerBoundaryTool) Name() string        { return t.name }
func (t *steerBoundaryTool) Description() string { return "test tool" }
func (t *steerBoundaryTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":true}`)
}
func (t *steerBoundaryTool) ReadOnly() bool { return true }
func (t *steerBoundaryTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	close(t.started)
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-t.release:
		return "completed normally", nil
	}
}

func TestImmediateSteerToolBoundaries(t *testing.T) {
	for _, tc := range []struct {
		label, name, args string
		interrupt         bool
	}{
		{"foreground shell", "bash", `{"command":"pwd"}`, true},
		{"wait", "wait", `{"timeout_seconds":30}`, true},
		{"file write", "edit_file", `{}`, false},
		{"background shell", "bash", `{"command":"pwd","run_in_background":true}`, false},
		{"background worker", "task", `{"run_in_background":true}`, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			target := &steerBoundaryTool{name: tc.name, started: make(chan struct{}), release: make(chan struct{})}
			a := New(nil, tool.NewRegistry(), NewSession(""), Options{}, event.Discard)
			a.steerRunActive = true
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			done := make(chan toolOutcome, 1)
			go func() {
				done <- a.executeSteerAware(ctx, &toolCallPlan{
					tool: target, runTool: target, runArgs: json.RawMessage(tc.args), cctx: ctx, readOnly: true,
				})
			}()
			select {
			case <-target.started:
			case <-ctx.Done():
				t.Fatal("tool did not start")
			}
			if !a.SteerItemNow("next", func() (SteerPayload, error) { return SteerPayload{Text: "change"}, nil }) {
				t.Fatal("guidance was not accepted")
			}
			if out := a.executeSteerAware(ctx, &toolCallPlan{runTool: target, cctx: ctx}); out.output != steerSkippedTool {
				t.Fatalf("old call was not skipped: %q", out.output)
			}
			if !tc.interrupt {
				close(target.release)
			}
			select {
			case out := <-done:
				interrupted := strings.Contains(out.output, "by user guidance") || strings.Contains(out.output, "Stopped waiting")
				if tc.interrupt != interrupted || (!tc.interrupt && out.output != "completed normally") {
					t.Fatalf("unexpected tool result: %q", out.output)
				}
			case <-ctx.Done():
				t.Fatal("tool did not finish")
			}
		})
	}
}

func TestWithdrawSteer(t *testing.T) {
	a := New(nil, tool.NewRegistry(), NewSession(""), Options{}, event.Discard)
	a.steerRunActive = true
	a.SteerItem("a", func() (SteerPayload, error) { return SteerPayload{Text: "a"}, nil })
	a.SteerItem("b", func() (SteerPayload, error) { return SteerPayload{Text: "b"}, nil })

	failure := errors.New("store unavailable")
	if withdrawn, err := a.WithdrawSteer("a", func() error { return failure }); withdrawn || !errors.Is(err, failure) {
		t.Fatalf("failed withdrawal = %t, %v", withdrawn, err)
	}
	if withdrawn, err := a.WithdrawSteer("a", func() error { return nil }); !withdrawn || err != nil {
		t.Fatalf("withdrawal = %t, %v", withdrawn, err)
	}
	if a.InterruptForSteer("a") {
		t.Fatal("withdrawn item can still interrupt")
	}
	got, id, _, ok := a.consumeSteer()
	if !ok || id != "b" || got.Text != "b" {
		t.Fatalf("sent payload = %+v, id = %q", got, id)
	}
	if withdrawn, err := a.WithdrawSteer("b", func() error { t.Fatal("attempted to remove consumed item"); return nil }); withdrawn || err != nil {
		t.Fatalf("withdrawal after delivery = %t, %v", withdrawn, err)
	}
	a.SteerItem("last", func() (SteerPayload, error) { return SteerPayload{Text: "last"}, nil })
	if withdrawn, err := a.WithdrawSteer("last", func() error { return nil }); !withdrawn || err != nil || a.hasReadySteer() {
		t.Fatalf("withdrawal of last item = %t, %v, ready = %t", withdrawn, err, a.hasReadySteer())
	}
}

func TestWithdrawSteerRacesDelivery(t *testing.T) {
	for range 50 {
		a := New(nil, tool.NewRegistry(), NewSession(""), Options{}, event.Discard)
		a.steerRunActive = true
		a.SteerItem("a", func() (SteerPayload, error) { return SteerPayload{Text: "a"}, nil })
		start := make(chan struct{})
		delivered := make(chan bool, 1)
		go func() {
			<-start
			_, _, _, ok := a.consumeSteer()
			delivered <- ok
		}()
		close(start)
		persisted := false
		withdrawn, err := a.WithdrawSteer("a", func() error { persisted = true; return nil })
		if consumed := <-delivered; err != nil || withdrawn != persisted || consumed == withdrawn {
			t.Fatalf("withdrawn = %t, persisted = %t, consumed = %t, error = %v", withdrawn, persisted, consumed, err)
		}
	}
}
