package openai

import (
	"context"
	"io"
	"net/http"
	"reasonix/internal/provider"
	"strings"
	"testing"
)

func TestUpstreamStream(t *testing.T) {
	body := `data: {"provider":{"name":"unknown"},"choices":[{"delta":{"content":"a"}}]}
data: {"provider":"  Alpha   Cloud ","choices":[{"delta":{"content":"b"}}]}
data: {"provider":"Alpha Cloud","choices":[]}
data: [DONE]
`
	out := make(chan provider.Chunk, 10)
	_, err := (&client{}).readStream(context.Background(), &http.Response{Body: io.NopCloser(strings.NewReader(body))}, out)
	if err != nil {
		t.Fatal(err)
	}
	close(out)
	var route, text string
	for c := range out {
		switch c.Type {
		case provider.ChunkUpstream:
			route += c.Text
		case provider.ChunkText:
			text += c.Text
		}
	}
	if route != "Alpha Cloud" || text != "ab" {
		t.Fatalf("%q %q", route, text)
	}
}
