package serve

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/shownfile"
)

func TestShownFileHubRequiresDesktopCookie(t *testing.T) {
	root := t.TempDir()
	t.Setenv("REASONIX_HOME", root)
	t.Setenv("XDG_CACHE_HOME", root)
	h := NewHub(HubOptions{Serve: config.ServeConfig{AuthMode: "token"}})
	rt := hubRuntime(t, h, root)
	path := filepath.Join(root, "report.txt")
	if err := os.WriteFile(path, []byte("test result"), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := shownfile.Publish(path, info)
	if err != nil {
		t.Fatal(err)
	}
	handler := h.Handler()
	get := func(auth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/rt/"+rt.ID+"/attachments/shown?id="+id, nil)
		if auth {
			req.AddCookie(&http.Cookie{Name: "reasonix_token", Value: h.AuthToken()})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	if w := get(false); w.Code == 200 {
		t.Fatal("missing authentication")
	}
	if w := get(true); w.Code != 200 || w.Header().Get("Content-Type") != "application/octet-stream" || w.Body.String() != "test result" {
		t.Fatalf("download: %d %q", w.Code, w.Body)
	}
}
