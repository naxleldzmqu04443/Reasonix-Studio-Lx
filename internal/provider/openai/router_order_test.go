package openai

import (
	"reasonix/internal/provider"
	"slices"
	"testing"
)

func TestOpenRouterOnlyOrder(t *testing.T) {
	u := "https://openrouter.ai/api/v1"
	c := &client{baseURL: u, chatURL: u + "/chat/completions", model: "preset/glmabc"}
	req := provider.Request{}
	if auto := c.buildRequest(req); auto.Model != "@preset/glmabc" || auto.ExtraBody["provider"] != nil {
		t.Fatalf("auto: %+v", auto)
	}
	req.OpenRouterOrder = []string{"baidu", "other/fp8"}
	c.extraBody = map[string]any{"provider": map[string]any{"zdr": true, "sort": "price"}}
	wire := c.buildRequest(req)
	p := wire.ExtraBody["provider"].(map[string]any)
	if p["allow_fallbacks"] != false || p["sort"] != nil || p["zdr"] != true ||
		!slices.Equal(p["only"].([]string), req.OpenRouterOrder) || !slices.Equal(p["order"].([]string), req.OpenRouterOrder) {
		t.Fatal(p)
	}
	if c.extraBody["provider"].(map[string]any)["only"] != nil {
		t.Fatal("modified defaults")
	}
	c.chatURL = "https://other.test/openrouter.ai"
	if c.OpenRouterSource() != nil || c.buildRequest(req).Model != "preset/glmabc" {
		t.Fatal("bad host")
	}
}
