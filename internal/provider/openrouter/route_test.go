package openrouter

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestExactEndpointSelection(t *testing.T) {
	tags := strings.Fields("fireworks fireworks/spot fireworks/spot/flex fireworks/flex fireworks/us/spot fireworks/us fireworks/ultrafast other/fp8 other/fp8/us other/fp8/us/fast other/fp8/eu other/fp8/uk other/fp8/us-east5 other/fp8/us/priority other/fp8/us/ultrafast other/fp8/us/turbo third")
	for _, tag := range tags {
		excluded, err := exclusions([]string{tag}, tags)
		if err != nil {
			t.Fatal(tag, err)
		}
		for _, candidate := range tags {
			matches := func(parent string) bool {
				return matchKey(candidate) == matchKey(parent) || strings.HasPrefix(matchKey(candidate), matchKey(parent)+"/")
			}
			got := matches(tag) && !slices.ContainsFunc(excluded, matches)
			if got != (matchKey(candidate) == matchKey(tag)) {
				t.Fatalf("%v with ignore %q and candidate %v: %v", tag, excluded, candidate, got)
			}
		}
	}
	for _, tc := range []struct{ selected, excluded string }{
		{"fireworks/us", "fireworks/us/spot"},
		{"fireworks/spot", "fireworks/spot/flex"},
		{"fireworks/spot/flex fireworks/us/spot fireworks/ultrafast", ""},
		{"fireworks fireworks/spot fireworks/flex", "fireworks/spot/flex fireworks/ultrafast fireworks/us fireworks/us/spot"},
		{"other/fp8/us other/fp8/us/fast third", "other/fp8/us/turbo other/fp8/us/ultrafast"},
	} {
		got, err := exclusions(strings.Fields(tc.selected), tags)
		if err != nil || !slices.Equal(got, strings.Fields(tc.excluded)) {
			t.Fatal(tc, got, err)
		}
	}
	for _, invalid := range []string{"fireworks fireworks/spot/flex", "other/fp8 other/fp8/us/fast", "fireworks/eu"} {
		if _, err := exclusions(strings.Fields(invalid), tags); err == nil {
			t.Fatal("accepted", invalid)
		}
	}
}

func TestExactColdStart(t *testing.T) {
	const id = "fixture/cold"
	ctx := context.Background()
	calls := 0
	shared.orders[id] = []string{"fireworks"}
	defer delete(shared.orders, id)
	defer delete(shared.models, id)
	s := New(Source{Model: id, Client: &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/api/v1/models/"+id+"/endpoints" || r.Header.Get("Authorization") != "" {
			t.Fatal(r.URL.Path)
		}
		data := `{"data":{"endpoints":[{"tag":"fireworks"},{"tag":"fireworks/us"},{"tag":"fireworks/ultrafast"}]}}`
		if calls == 2 {
			data = `{"data":{"endpoints":[{"tag":"fireworks/us"}]}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}})
	if order, ignore, err := s.Route(ctx, []string{}); err != nil || len(order)+len(ignore) != 0 || calls != 0 {
		t.Fatal("local auto", order, ignore, err)
	}
	for i := 0; i < 2; i++ {
		order, ignore, err := s.Route(ctx, nil)
		if err != nil || !slices.Equal(order, shared.orders[id]) || strings.Join(ignore, ",") != "fireworks/ultrafast,fireworks/us" || calls != 1 {
			t.Fatal(order, ignore, calls, err)
		}
	}
	shared.models[id].routes.at = time.Time{}
	if _, _, err := s.Route(ctx, nil); err == nil || calls != 2 {
		t.Fatal("removed endpoint must not route to a child")
	}
}
