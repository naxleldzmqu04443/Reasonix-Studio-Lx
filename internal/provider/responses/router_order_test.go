package responses

import (
	"reasonix/internal/provider"
	"testing"
)

func TestOpenRouterSessionReasoning(t *testing.T) {
	c := &client{baseURL: "https://openrouter.ai/api/v1", requestURL: "https://openrouter.ai/api/v1/responses", model: "preset/example", effort: "max"}
	body, _, _ := c.buildRequestBody(provider.Request{OpenRouterOrder: []string{"baidu"}})
	r, _ := body["reasoning"].(map[string]any)
	p, _ := body["provider"].(map[string]any)
	if r["effort"] != "max" || p["require_parameters"] != true || p["allow_fallbacks"] != false {
		t.Fatalf("reasoning=%v provider=%v", r, p)
	}
}
