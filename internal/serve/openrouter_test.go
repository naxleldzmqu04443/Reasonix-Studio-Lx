package serve

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/provider"
	"reasonix/internal/provider/openai"
	"reasonix/internal/provider/openrouter"
	"reasonix/internal/tool"
)

type routerFixture func(*http.Request) (*http.Response, error)

func (f routerFixture) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestOpenRouterPaneToRequest(t *testing.T) {
	p, err := openai.New(provider.Config{Name: "test", BaseURL: "https://openrouter.ai/api/v1", Model: "preset/glmabc", APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	src := p.(openrouter.Gateway).OpenRouterSource()
	src.Client.Transport = routerFixture(func(r *http.Request) (*http.Response, error) {
		payload := ""
		switch r.URL.Path {
		case "/api/v1/presets/glmabc":
			payload = `{"data":{"designated_version":{"config":{"model":"z-ai/glm-5"}}}}`
		case "/api/v1/models/z-ai/glm-5/endpoints":
			payload = `{"data":{"endpoints":[{"tag":"baidu","provider_name":"Baidu","quantization":"unknown"}]}}`
		case "/api/v1/chat/completions":
			var body struct {
				Model    string
				Provider struct {
					Only     []string
					Fallback bool `json:"allow_fallbacks"`
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "@preset/glmabc" || len(body.Provider.Only) != 1 || body.Provider.Only[0] != "baidu" || body.Provider.Fallback {
				t.Errorf("route %+v", body)
			}
			payload = "data: {\"provider\":\"Baidu\",\"model\":\"z-ai/glm-5\",\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
	bc := NewBroadcaster()
	a := agent.New(p, tool.NewRegistry(), agent.NewSession("test"), agent.Options{}, bc)
	ctl := control.New(control.Options{Executor: a, Sink: bc})
	defer ctl.Close()
	s := &Server{ctrl: ctl, bc: bc}
	w := httptest.NewRecorder()
	s.context(w, httptest.NewRequest("GET", "/context", nil))
	if !strings.Contains(w.Body.String(), `"openRouter":true`) {
		t.Fatal(w.Body.String())
	}
	w = httptest.NewRecorder()
	s.openRouterRoutes(w, httptest.NewRequest("GET", "/openrouter", nil))
	var list openrouter.Catalog
	if json.Unmarshal(w.Body.Bytes(), &list) != nil || list.Model != "z-ai/glm-5" {
		t.Fatal(w.Body.String())
	}
	w = httptest.NewRecorder()
	s.openRouterRoutes(w, httptest.NewRequest("POST", "/openrouter", strings.NewReader(`{"order":["baidu"],"version":"`+list.Version+`"}`)))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	w = httptest.NewRecorder()
	s.context(w, httptest.NewRequest("GET", "/context", nil))
	if body := w.Body.String(); !strings.Contains(body, `"routeHint":{"name":"Baidu","selected":true}`) || strings.Contains(body, `"upstream":`) {
		t.Fatal("route hint must be separate from the live upstream", body)
	}
	if err := a.Run(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	// Auto has no selected label, so this must come from the streamed response.
	router := a.OpenRouter()
	current, err := router.List(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := router.Select(current.Version, nil); err != nil {
		t.Fatal(err)
	}
	if hint := openrouter.New(*src).Hint(); hint == nil || hint.Selected || hint.Name != "Baidu" {
		t.Fatal("new session lost the received provider name", hint)
	}
}

func TestOpenRouterScopeToWire(t *testing.T) {
	for _, protocol := range []string{"deepseek", ""} {
		t.Run("max-"+protocol, func(t *testing.T) {
			id := "test/route-max-" + protocol + "end"
			p, err := openai.New(provider.Config{Name: "test", BaseURL: "https://openrouter.ai/api/v1", Model: id, APIKey: "test", Extra: map[string]any{"effort": "max", "reasoning_protocol": protocol}})
			if err != nil {
				t.Fatal(err)
			}
			src := p.(openrouter.Gateway).OpenRouterSource()
			var sent []string
			src.Client.Transport = routerFixture(func(r *http.Request) (*http.Response, error) {
				var reply string
				switch r.URL.Path {
				case "/api/v1/models/" + id + "/endpoints":
					reply = `{"data":{"endpoints":[{"tag":"vendor"},{"tag":"other"}]}}`
				case "/api/v1/chat/completions":
					var body struct {
						Effort   string `json:"reasoning_effort"`
						Provider *struct {
							Only     []string
							Strict   bool `json:"require_parameters"`
							Fallback bool `json:"allow_fallbacks"`
						}
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Effort != "max" {
						t.Fatalf("effort %+v %v", body, err)
					}
					tag := "auto"
					if v := body.Provider; v != nil {
						if len(v.Only) != 1 || !v.Strict || v.Fallback {
							t.Fatalf("wrong policy %+v", v)
						}
						tag = v.Only[0]
					}
					sent = append(sent, tag)
					reply = "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
			})
			makePane := func() (*agent.Agent, *Server) {
				bc := NewBroadcaster()
				a := agent.New(p, tool.NewRegistry(), agent.NewSession("test"), agent.Options{}, bc)
				ctl := control.New(control.Options{Executor: a, Sink: bc})
				t.Cleanup(func() { ctl.Close() })
				return a, &Server{ctrl: ctl, bc: bc}
			}
			a, s := makePane()
			b, _ := makePane()
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			selectRoute := func(scope, tags string) {
				cat, err := a.OpenRouter().List(ctx, false)
				if err != nil {
					t.Fatal(err)
				}
				w := httptest.NewRecorder()
				s.openRouterRoutes(w, httptest.NewRequest("POST", "/openrouter", strings.NewReader(`{"order":`+tags+`,"scope":"`+scope+`","version":"`+cat.Version+`"}`)))
				if w.Code != 200 {
					t.Fatal(w.Body.String())
				}
			}
			run := func(ag *agent.Agent) {
				if err := ag.Run(ctx, "hi"); err != nil {
					t.Fatal(err)
				}
			}
			selectRoute("model", `["other"]`)
			selectRoute("session", `["vendor"]`)
			run(a)
			run(b)
			selectRoute("session", "[]")
			run(a)
			run(b)
			selectRoute("model", "[]")
			run(b)
			if strings.Join(sent, ",") != "vendor,other,auto,other,auto" {
				t.Fatal(sent)
			}
		})
	}
}
