package openrouter

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
)

func TestGroupStatsPreferStandard(t *testing.T) {
	data := `{"variantGroups":[{"variant":"batch","endpoints":[{"id":"b","provider_slug":"kt/fp8"}]},{"variant":"standard","endpoints":[{"id":"s","provider_slug":"kt/fp8"},{"id":"n","provider_slug":"near-ai/fp8"}]},{"variant":"tee","endpoints":[{"id":"t","provider_slug":"near-ai/fp8"}]}],"state":{"data":[{"id":"s","stats":{"p50_latency":283,"p50_throughput":97}}]},"queryKey":["model-page","endpointStats"]}`
	b, _ := json.Marshal(data)
	page := append([]byte("self.__next_f.push([1,"), b...)
	st := modelStats(page, "z-ai/glm-5.3-flash")
	if st.ids["kt/fp8"] != "s" || st.ids["near-ai/fp8"] != "n" || st.meta["s"].Stats == nil || *st.meta["s"].Stats.Throughput != 97 {
		t.Fatal(st)
	}
	tee := modelStats(page, "z-ai/glm-5.3-flash:tee")
	if tee.ids["near-ai/fp8"] != "t" || tee.ids["kt/fp8"] != "" {
		t.Fatal(tee)
	}
}
func TestRouteScopeIsolation(t *testing.T) {
	const id = "test/isolated"
	a, b := New(Source{Model: id}), New(Source{Model: id})
	shared.models[id] = &modelCache{catalog: Catalog{Model: id, Version: "one", Rows: []Endpoint{{Tag: "first"}, {Tag: "other"}}}}
	defer delete(shared.models, id)
	defer delete(shared.orders, id)
	ctx := context.Background()
	m, err := a.Select("one", []string{"first"})
	if err != nil {
		t.Fatal(err)
	}
	local, err := a.SelectScope(m.Version, []string{"other"}, "session")
	if err != nil || local.Scope != "session" || !slices.Equal(a.Order(ctx), []string{"other"}) || !slices.Equal(b.Order(ctx), []string{"first"}) {
		t.Fatal(local, err)
	}
	if _, err := b.SelectScope(local.Version, nil, "session"); err == nil {
		t.Fatal("cross session")
	}
	if _, err := a.SelectScope(local.Version, nil, "session"); err != nil || a.Override() == nil || len(a.Order(ctx)) != 0 || b.Override() != nil {
		t.Fatal(err)
	}
	if _, err := b.Select(m.Version, []string{"other"}); err != nil || a.Override() != nil || !slices.Equal(a.Order(ctx), []string{"other"}) {
		t.Fatal(err)
	}
}
