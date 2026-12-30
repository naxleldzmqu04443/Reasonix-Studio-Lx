package builtin

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reasonix/internal/shownfile"
	"testing"
)

func TestShowFileListAndDownload(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", root)
	path := filepath.Join(root, "result.txt")
	if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	s := showFile{workDir: root}
	output, err := s.Execute(context.Background(), json.RawMessage(`{"files":[["报告","result.txt","txt"],["","result.txt",""]]}`))
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Files []shownEntry }
	if json.Unmarshal([]byte(output), &out) != nil || len(out.Files) != 2 || out.Files[1].Format != "txt" || out.Files[0].Size != 5 {
		t.Fatal(output)
	}
	get := func(id string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		shownfile.Download(w, httptest.NewRequest("GET", "/?id="+id, nil))
		return w
	}
	id := out.Files[0].ID
	if w := get(id); w.Code != 200 || w.Body.String() != "hello" {
		t.Fatal(w.Code, w.Body)
	}
	if get("../result.txt").Code != 404 {
		t.Fatal("accepted a path")
	}
	if err := os.WriteFile(path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if get(id).Code != 409 {
		t.Fatal("changed content served")
	}
	for _, arg := range []string{`{"files":[]}`, `{"files":[["x",".",""]]}`, `[["a","missing",""]]`, `[["a","result.txt"]]`} {
		if _, err := s.Execute(context.Background(), json.RawMessage(arg)); err == nil {
			t.Fatal(arg)
		}
	}
	s.forbidRoots = []string{root}
	if _, err := s.Execute(context.Background(), json.RawMessage(`[["a","result.txt","txt"]]`)); err == nil {
		t.Fatal("read protected file")
	}
}
