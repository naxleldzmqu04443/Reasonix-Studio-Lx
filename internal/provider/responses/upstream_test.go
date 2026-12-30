package responses

import (
	"context"
	"encoding/json"
	"reasonix/internal/provider"
	"testing"
)

func TestUpstreamRoute(t *testing.T) {
	out := make(chan provider.Chunk, 4)
	tr := newTurn(&client{}, out)
	var e sseEvent
	if err := json.Unmarshal([]byte(`{"type":"response.created","response":{"provider":"Gateway X"}}`), &e); err != nil {
		t.Fatal(err)
	}
	tr.apply(context.Background(), e)
	tr.apply(context.Background(), e)
	if len(out) != 1 {
		t.Fatal(len(out))
	}
	if c := <-out; c.Type != provider.ChunkUpstream || c.Text != "Gateway X" {
		t.Fatal(c)
	}
}
