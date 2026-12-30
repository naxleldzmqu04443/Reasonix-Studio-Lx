package serve

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/provider/openai"
	"reasonix/internal/provider/openrouter"
	"reasonix/internal/provider/responses"
)

func TestExactRouteWire(t *testing.T) {
	const url = "https://openrouter.ai/api/v1"
	for _, api := range []string{"chat", "responses"} {
		t.Run(api, func(t *testing.T) {
			id := "routefixture/" + api
			var p provider.Provider
			if api == "chat" {
				var err error
				p, err = openai.New(provider.Config{Name: "exact", BaseURL: url, Model: "preset/exact-route", APIKey: "test", Extra: map[string]any{
					"effort": "max", "extra_body": map[string]any{"service_tier": "flex", "provider": map[string]any{"zdr": true}}}})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				p = responses.New(responses.Config{Name: "exact", BaseURL: url, Model: id, APIKey: "test", Effort: "max"})
			}
			src := p.(openrouter.Gateway).OpenRouterSource()
			session := openrouter.New(*src)
			var sent int
			var want, blocked []string
			src.Client.Transport = routerFixture(func(r *http.Request) (*http.Response, error) {
				payload := ""
				switch r.URL.Path {
				case "/api/v1/presets/exact-route":
					payload = `{"data":{"designated_version":{"config":{"model":"routefixture/chat"}}}}`
				case "/api/v1/models/" + id + "/endpoints":
					payload = `{"data":{"endpoints":[{"tag":"fireworks"},{"tag":"fireworks/spot"},{"tag":"fireworks/spot/flex"},{"tag":"fireworks/ultrafast"},{"tag":"fireworks/us"},{"tag":"fireworks/us/spot"},{"tag":"fireworks/flex"},{"tag":"other"}]}}`
				case "/api/v1/chat/completions", "/api/v1/responses":
					sent++
					var body struct {
						Model     string
						Tier      json.RawMessage `json:"service_tier"`
						Effort    string          `json:"reasoning_effort"`
						Reasoning struct{ Effort string }
						Provider  struct {
							Order, Only, Ignore []string
							ZDR                 bool
							Strict              bool  `json:"require_parameters"`
							Fallback            *bool `json:"allow_fallbacks"`
						}
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Fatal(err)
					}
					route := body.Provider
					if !slices.Equal(route.Order, want) || !slices.Equal(route.Only, want) || !slices.Equal(route.Ignore, blocked) {
						t.Fatalf("want %v, ignore %v, got %+v", want, blocked, route)
					}
					if len(want) > 0 && (body.Tier != nil || !route.Strict || route.Fallback == nil || *route.Fallback) {
						t.Fatal("unexpected tier or fallback", body)
					}
					if api == "chat" {
						if body.Model != "@preset/exact-route" || !route.ZDR || body.Effort != "max" || (len(want) == 0 && string(body.Tier) != `"flex"`) {
							t.Fatal("chat defaults", body)
						}
						payload = "data: [DONE]\n\n"
					} else {
						if body.Reasoning.Effort != "max" || body.Tier != nil {
							t.Fatal("responses defaults", body)
						}
						payload = "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
			})
			ctx := context.Background()
			cat, err := session.List(ctx, false)
			if err != nil {
				t.Fatal(err)
			}
			tests := [][2]string{{"fireworks", "fireworks/flex fireworks/spot fireworks/spot/flex fireworks/ultrafast fireworks/us fireworks/us/spot"}, {"fireworks/spot", "fireworks/spot/flex"}, {"fireworks/us other", "fireworks/us/spot"}, {"fireworks/spot/flex", ""}, {"fireworks/ultrafast", ""}, {"fireworks/flex", ""}, {"fireworks/us/spot", ""}, {"", ""}}
			for _, tc := range tests {
				want, blocked = strings.Fields(tc[0]), strings.Fields(tc[1])
				cat, err = session.SelectScope(cat.Version, want, "session")
				if err != nil {
					t.Fatal(err)
				}
				ch, err := p.Stream(ctx, provider.Request{OpenRouterOrder: session.Override(), Messages: []provider.Message{{Role: provider.RoleUser, Content: "hi"}}})
				if err != nil {
					t.Fatal(err)
				}
				for range ch {
				}
			}
			if sent != len(tests) {
				t.Fatal("requests", sent)
			}
		})
	}
}
