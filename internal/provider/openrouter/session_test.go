package openrouter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOpenRouterRoutesByResolvedModel(t *testing.T) {
	t.Cleanup(func() {
		shared = registry{models: map[string]*modelCache{}, aliases: map[string]string{}, orders: map[string][]string{}}
	})
	shared = registry{models: map[string]*modelCache{}, aliases: map[string]string{}, orders: map[string][]string{}}
	file := filepath.Join(t.TempDir(), "routes.json")
	if err := LoadPreferences(file); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		reply := ""
		if r.URL.Host != "openrouter.ai" {
			t.Errorf("unexpected host %q", r.URL.Host)
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/presets/") {
			if r.Header.Get("Authorization") != "Bearer fake" {
				t.Error("missing preset auth")
			}
			reply = `{"data":{"designated_version":{"config":{"model":"vendor/demo"}}}}`
		} else {
			if r.Header.Get("Authorization") != "" {
				t.Error("credential reached public endpoint")
			}
			if r.URL.Path == "/api/v1/models/vendor/demo/endpoints" {
				reply = `{"data":{"endpoints":[{"provider_name":"Baidu","tag":"baidu","quantization":"unknown","pricing":{"prompt":"0.000000015"}},{"tag":"other/fp8","quantization":"fp8"}]}}`
			}
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}
	session := func(id string) *Session {
		return New(Source{Client: client, Model: id, Key: func() string { return "fake" }})
	}
	ctx := context.Background()
	first := session("@preset/anything")
	list, err := first.List(ctx, false)
	if err != nil || list.Model != "vendor/demo" || len(list.Order) > 0 || len(list.Rows) != 2 {
		t.Fatal(err, list)
	}
	if _, err = first.Select(list.Version, []string{"fake"}); err == nil {
		t.Fatal("unlisted tag")
	}
	want := []string{"other/fp8", "baidu"}
	selected, err := first.Select(list.Version, want)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"@preset/anything", "preset/anything", "vendor/demo", "preset/other"} {
		if order := session(id).Order(ctx); !slices.Equal(order, want) {
			t.Fatal(id, order)
		}
	}
	if _, err = first.Select(list.Version, nil); err == nil {
		t.Fatal("stale write accepted")
	}
	glm := session("preset/glmabc")
	glm.Observe("z-ai/glm-5")
	if len(glm.Order(ctx)) > 0 {
		t.Fatal("leaked route to GLM")
	}
	b, err := os.ReadFile(file)
	if err != nil || !json.Valid(b) || strings.Contains(string(b), "fake") || strings.Contains(string(b), "preset") {
		t.Fatal(err, string(b))
	}
	if _, err = first.Select(selected.Version, []string{}); err != nil || len(session("vendor/demo").Order(ctx)) > 0 {
		t.Fatal("auto", err)
	}
}

func TestOpenRouterAddress(t *testing.T) {
	if !Official("https://openrouter.ai/api/v1") || WireModel("preset/foo") != "@preset/foo" {
		t.Fatal("official URL")
	}
	for _, url := range []string{"https://openrouter.ai.example.com", "https://example.net/openrouter.ai", "https://openrouter.ai@other.com", "http://openrouter.ai"} {
		if Official(url) {
			t.Error(url)
		}
	}
}
func TestOpenRouterStats(t *testing.T) {
	text := `{"endpoints":[{"id":"abc","provider_slug":"baidu"}],"providerSummaries":[{"endpointId":"abc","totalTokens":300}],"state":{"data":{"abc":[{"date":"2026-12-29","uptime":99.9,"judgedMinutes": 14}]}}}`
	b, _ := json.Marshal(text)
	st := readStats(append([]byte("self.__next_f.push([1,"), b...))
	id := st.ids["baidu"]
	if id != "abc" || len(st.days[id]) != 1 || st.summaries[id] == nil || *st.summaries[id].Tokens != 300 {
		t.Fatal(st)
	}
}
