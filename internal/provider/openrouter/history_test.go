package openrouter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestHistoryMatchesResolvedEndpoint(t *testing.T) {
	const model = "test/stats-live"
	const stats = `{"endpoints":[{"id":"a","provider_slug":"vendor/fp8","provider_permaslug":"vendor","model":{"permaslug":"test/version"}}],"state":{"data":[{"id":"a","stats":{"p50_latency":325,"p50_throughput":189}}]},"queryKey":["model-page","endpointStats"]}`
	page, _ := json.Marshal(stats)
	s := New(Source{Model: model, Client: &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "" || req.URL.Host != "openrouter.ai" {
			t.Error("unexpected credential or host")
		}
		var reply string
		switch req.URL.Path {
		case "/" + model:
			reply = "self.__next_f.push([1," + string(page) + "])"
		case "/api/v1/models/" + model + "/endpoints":
			reply = `{"data":{"endpoints":[{"tag":"vendor/fp8","throughput_last_30m":{"p50":207}}]}}`
		case statsPath + "uptime-hourly":
			if req.URL.Query().Get("id") != "a" {
				t.Error("wrong endpoint")
			}
			reply = `{"data":{"history":[{"date":"2026-02-01 02:00:00","uptime":100,"judgedMinutes":10},{"date":"2026-02-01 01:00:00","judgedMinutes":0}]}}`
		case statsPath + "provider-token-chart":
			q := req.URL.Query()
			if q.Get("provider") != "vendor" || q.Get("permaslug") != "test/version" {
				t.Error(q)
			}
			reply = `{"data":{"chartData":[{"x":"2026-02-01 00:00:00","ys":{"test/version":100000000,"other":10}}]}}`
		default:
			t.Error(req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})}})
	t.Cleanup(func() { shared.mu.Lock(); delete(shared.models, model); shared.mu.Unlock() })
	ctx := context.Background()
	c, err := s.List(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	r := c.Rows[0]
	if r.Latency == nil || *r.Latency.P50 != .325 || *r.Throughput.P50 != 207 {
		t.Fatal(r)
	}
	h, err := s.History(ctx, c.Version, r.Tag)
	if err != nil || len(h.Hours) != 2 || h.Hours[0].Minutes != 0 || len(h.Volumes) != 1 || h.Volumes[0].Tokens != 100000000 {
		t.Fatal(h, err)
	}
	if _, err = s.History(ctx, "old", r.Tag); err == nil {
		t.Fatal("stale selection")
	}
	if _, err = s.History(ctx, c.Version, "other"); err == nil {
		t.Fatal("unknown tag")
	}
}
