package openrouter

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPresetMemoryRestart(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "openrouter-routes.json")
	if err := os.WriteFile(file, []byte(`{"deepseek/demo":["baidu"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	reload := func() {
		t.Helper()
		if err := LoadPreferences(file); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = LoadPreferences("") })
	status := 200
	model := "deepseek/demo"
	src := Source{Name: "OpenRouter", Model: "@preset/deepseek1214", Key: func() string { return "private-test-key" },
		Client: &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
			code, payload := 200, ""
			switch r.URL.Path {
			case "/api/v1/presets/deepseek1214":
				code = status
				payload = `{"data":{"designated_version":{"config":{"model":"` + model + `"}}}}`
			case "/api/v1/models/deepseek/demo/endpoints", "/api/v1/models/z-ai/glm/endpoints":
				payload = `{"data":{"endpoints":[{"tag":"baidu","provider_name":"Baidu"},{"tag":"baidu/flex"},{"tag":"other","provider_name":"Other"}]}}`
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(payload))}, nil
		})}}
	reload()
	s := New(src)
	if s.PendingPreset() == "" || s.Hint() != nil {
		t.Fatal("first start should warm without guessing")
	}
	if err := s.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	if h := s.Hint(); h == nil || !h.Selected || h.Name != "Baidu" {
		t.Fatal(h)
	}
	s.RecordUpstream("Baidu")
	list, err := s.List(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SelectScope(list.Version, []string{"other"}, "session"); err != nil {
		t.Fatal(err)
	}
	if h := s.Hint(); h == nil || h.Name != "Other" {
		t.Fatal(h)
	}
	b, err := os.ReadFile(file + ".cache")
	if err != nil || strings.Contains(string(b), "private-test-key") || strings.Contains(string(b), "other") {
		t.Fatal("unexpected cache", err)
	}
	reload()
	src.Model = "preset/deepseek1214"
	status = 503
	s = New(src)
	if h := s.Hint(); h == nil || !h.Selected || h.Name != "Baidu" {
		t.Fatal("before network", h)
	}
	order, ignore, err := s.Route(ctx, nil)
	if err != nil || !slices.Equal(order, []string{"baidu"}) || !slices.Equal(ignore, []string{"baidu/flex"}) {
		t.Fatal(order, ignore, err)
	}
	list, err = s.List(ctx, false)
	if err != nil || !slices.Equal(list.Order, order) {
		t.Fatal(list, err)
	}
	other := src
	other.Name = "other-profile"
	if _, err = New(other).List(ctx, false); err == nil || err.Error() != "暂时无法读取预设模型，请在 Auto 下完成一次对话后刷新" {
		t.Fatal("missing lookup failure", err)
	}
	if _, err = s.Select(list.Version, nil); err != nil {
		t.Fatal(err)
	}
	reload()
	s = New(src)
	if h := s.Hint(); h == nil || h.Selected || h.Name != "Baidu" {
		t.Fatal("previous provider", h)
	}
	if order, ignore, err = s.Route(ctx, nil); err != nil || len(order)+len(ignore) != 0 {
		t.Fatal("Auto must remain Auto")
	}
	if s.PendingPreset() == "" {
		t.Fatal("recheck restored Auto hint on startup")
	}
	status, model = 200, "z-ai/glm"
	if list, err = s.List(ctx, true); err != nil || list.Model != model || s.Hint() != nil {
		t.Fatal("changed preset", err, list)
	}
	reload()
	if New(src).Hint() != nil {
		t.Fatal("old provider leaked across model change")
	}
	s = New(src)
	s.Observe("deepseek/demo")
	reload()
	if h := New(src).Hint(); h == nil || h.Name != "Baidu" {
		t.Fatal("response not persisted", h)
	}
}

func TestProviderDisplayNameRestart(t *testing.T) {
	const id = "vendor/fixture"
	file := filepath.Join(t.TempDir(), "routes.json")
	if err := os.WriteFile(file, []byte(`{"vendor/fixture":["baidu"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = LoadPreferences("") })
	ctx := context.Background()
	calls := 0
	src := Source{Model: id, Client: &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		payload := ""
		switch r.URL.Path {
		case "/api/v1/models/" + id + "/endpoints":
			calls++
			payload = `{"data":{"endpoints":[{"tag":"baidu","provider_name":"Baidu"},{"tag":"near-ai/fp8","provider_name":"Near AI"},{"tag":"fireworks/us/spot","provider_name":"Fireworks"}]}}`
		case "/" + id:
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})}}
	reload := func() *Session {
		t.Helper()
		if err := LoadPreferences(file); err != nil {
			t.Fatal(err)
		}
		return New(src)
	}
	check := func(s *Session, name, tag string) {
		t.Helper()
		h := s.Hint()
		if h == nil || !h.Selected || h.Name != name || !slices.Equal(s.Order(ctx), []string{tag}) {
			t.Fatalf("got %+v, expected %s (%s)", h, name, tag)
		}
	}
	s := reload()
	if err := s.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	check(s, "Baidu", "baidu")
	s = reload()
	check(s, "Baidu", "baidu")
	if calls != 1 || s.PendingPreset() != "" {
		t.Fatal("cached name should not need a second lookup", calls)
	}
	s.RecordUpstream("Baidu")
	cat, err := s.List(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	cat, err = s.Select(cat.Version, []string{"near-ai/fp8"})
	if err != nil {
		t.Fatal(err)
	}
	check(s, "Near AI", "near-ai/fp8")
	if _, err = s.SelectScope(cat.Version, []string{"fireworks/us/spot"}, "session"); err != nil {
		t.Fatal(err)
	}
	check(s, "Fireworks", "fireworks/us/spot")
	check(reload(), "Near AI", "near-ai/fp8")
	// A legacy cache has only the previous response, no endpoint name mapping.
	if err = os.WriteFile(file+".cache", []byte(`{"recent":{"vendor/fixture":"Baidu"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte(`{"vendor/fixture":["baidu"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	s = reload()
	check(s, "Baidu", "baidu")
	if s.PendingPreset() != "" {
		t.Fatal("existing response ignored")
	}
}
