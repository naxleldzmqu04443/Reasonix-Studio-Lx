// Package shownfile keeps small receipts so re-opening a transcript after a
// restart can still download its files. No download request accepts a path.
package shownfile

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type receipt struct {
	Path     string
	Size     int64
	Modified time.Time
}

func location(id string) (string, error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "Reasonix", "shown-files", id+".json"), nil
}

// Publish receives a canonical path already checked against the workspace.
func Publish(path string, info os.FileInfo) (string, error) {
	var key [32]byte
	rand.Read(key[:])
	id := hex.EncodeToString(key[:])
	file, err := location(id)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return "", err
	}
	data, err := json.Marshal(receipt{path, info.Size(), info.ModTime()})
	if err != nil {
		return "", err
	}
	if err = os.WriteFile(file, data, 0600); err != nil {
		return "", err
	}
	return id, nil
}

func Download(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if len(id) != 64 || strings.Trim(id, "abcdef0123456789") != "" {
		http.NotFound(w, r)
		return
	}
	file, err := location(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(file)
	var ref receipt
	if err != nil || json.Unmarshal(data, &ref) != nil {
		http.NotFound(w, r)
		return
	}
	path, err := filepath.EvalSymlinks(ref.Path)
	if err != nil || path != ref.Path {
		http.NotFound(w, r)
		return
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != ref.Size || !info.ModTime().Equal(ref.Modified) {
		http.Error(w, "file changed", http.StatusConflict)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", ref.Modified, f)
}
