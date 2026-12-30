package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/eventwire"
	"reasonix/internal/tool"
)

func TestUpstreamChanges(t *testing.T) {
	var r sessionRuntime
	var got []event.Event
	sink := event.FuncSink(func(e event.Event) { got = append(got, e) })
	for _, name := range []string{"", "A", "A", "", "A", "B", "B", "", "C"} {
		r.reportUpstream(name, sink)
	}
	// An empty name (interrupted request, or a response without the metadata)
	// keeps the last identified route instead of blanking the display.
	if len(got) != 3 || got[0].Text != "A" || got[1].Detail != "A" || got[1].Text != "B" || got[2].Detail != "B" || got[2].Text != "C" {
		t.Fatal(got)
	}
	r.reset(nil)
	r.reportUpstream("D", sink)
	if got[len(got)-1].Detail != "" {
		t.Fatal("cross-session alert")
	}
}

func TestUpstreamChatStreamToMetrics(t *testing.T) {
	names := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		select {
		case name := <-names:
			fmt.Fprintf(w, "data: {\"provider\":%q,\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n", name)
		default:
			t.Error("unexpected extra request")
		}
	}))
	defer srv.Close()
	a, _ := newAgent(t, srv.URL, tool.NewRegistry(), 100000, 4)
	var switched []string
	a.svc.sink = event.FuncSink(func(e event.Event) {
		if e.Kind == event.Upstream {
			w := eventwire.ToWire(e)
			if w.Kind != "upstream" {
				t.Errorf("unexpected wire kind %s", w.Kind)
			}
			if w.Detail != "" {
				switched = append(switched, w.Detail+" -> "+w.Text)
			}
		}
	})
	for _, tc := range []struct{ name, want string }{{"Alpha", "Alpha"}, {"Alpha", "Alpha"}, {"Beta", "Beta"}, {"", "Beta"}} {
		names <- tc.name
		if err := a.Run(context.Background(), "hello"); err != nil {
			t.Fatal(err)
		}
		if got := a.ContextBreakdown().Upstream; got != tc.want {
			t.Fatalf("provider %q, want %q", got, tc.want)
		}
	}
	if len(switched) != 1 || switched[0] != "Alpha -> Beta" {
		t.Fatal(switched)
	}
}
