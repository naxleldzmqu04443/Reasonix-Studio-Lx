package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"reasonix/internal/billing"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

func TestReportedCostPresetStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string
			Provider struct{ Only []string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "@preset/test" || len(req.Provider.Only) != 1 || req.Provider.Only[0] != "baidu" {
			t.Errorf("missing preset route: %+v", req)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"provider":"Baidu","choices":[{"delta":{"content":"ok"}}]}

data: {"choices":[],"usage":{"prompt_tokens":80,"completion_tokens":1,"cost":0.000012345,"cost_details":{"upstream_inference_cost":0.9}}}

data: [DONE]

`)
	}))
	defer srv.Close()
	p, err := New(provider.Config{Name: "router", BaseURL: srv.URL, Model: "@preset/test", APIKey: "test", Extra: map[string]any{"extra_body": map[string]any{"provider": map[string]any{"only": []string{"baidu"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := p.Stream(context.Background(), provider.Request{Messages: []provider.Message{{Role: provider.RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	var ledger billing.Ledger
	var upstream string
	for c := range ch {
		switch c.Type {
		case provider.ChunkError:
			t.Fatal(c.Err)
		case provider.ChunkUpstream:
			upstream = c.Text
		case provider.ChunkUsage:
			q := event.EnsureCostQuote(event.Event{Kind: event.Usage, Usage: c.Usage}, nil)
			ledger.Add(*q, billing.UsageTokens{}, time.Now())
		}
	}
	q := ledger.Total("CNY")
	if upstream != "Baidu" || q.Estimated || q.Selected == nil || q.Selected.Currency != "USD" || q.Selected.Amount != "0.000012345" {
		t.Fatalf("%s %+v", upstream, q)
	}
}
