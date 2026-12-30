package builtin

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/tool"
)

func TestViewImageWorkspaceAndConfinement(t *testing.T) {
	dir := t.TempDir()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "picture.bin")
	if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	ts := (Workspace{Dir: dir}).Tools("view_image")
	if len(ts) != 1 {
		t.Fatalf("tools: %v", ts)
	}
	out, images, err := ts[0].(tool.ImageTool).ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": "picture.bin"}))
	if err != nil || !strings.Contains(out, "2x3") || len(images) != 1 || images[0] != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(b.Bytes()) {
		t.Fatalf("output=%s images=%v err=%v", out, images, err)
	}
	alias := filepath.Join(t.TempDir(), "alias.png")
	if err := os.Symlink(path, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, p := range []string{path, alias} {
		_, images, err := (viewImage{forbidRoots: realRoots([]string{dir})}).ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": p}))
		if err == nil || len(images) != 0 {
			t.Fatalf("forbidden image read: %s", p)
		}
	}
}

func TestViewImageDescriptionDiscouragesUnnecessaryVisualReads(t *testing.T) {
	description := (viewImage{}).Description()
	for _, phrase := range []string{"pixels are necessary", "Avoid calls", "prior inspection", "redundantly"} {
		if !strings.Contains(description, phrase) {
			t.Fatalf("description does not contain %q: %s", phrase, description)
		}
	}
}

func TestViewImageRejectsInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string][]byte{"text.png": []byte("not an image"), "empty.png": nil} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		_, images, err := (viewImage{}).ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": p}))
		if err == nil || len(images) != 0 {
			t.Fatalf("accepted %s", name)
		}
	}
	for _, p := range []string{"", dir, filepath.Join(dir, "missing")} {
		_, _, err := (viewImage{}).ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": p}))
		if err == nil {
			t.Fatalf("accepted %q", p)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := (viewImage{}).ExecuteWithImages(ctx, argsJSON(t, map[string]any{"path": "x"})); !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v", err)
	}
}

func TestViewImageAlwaysPreservesStableArtifact(t *testing.T) {
	dir := t.TempDir()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 5))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "temporary.png"), b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	args := argsJSON(t, map[string]any{"path": "temporary.png"})
	view := (Workspace{Dir: dir}).Tools("view_image")[0]
	out, images, artifact, err := view.(tool.ArtifactImageTool).ExecuteWithImageArtifact(context.Background(), args)
	if err != nil || artifact == "" || len(images) != 1 {
		t.Fatalf("output=%q artifact=%q images=%d err=%v", out, artifact, len(images), err)
	}
	if !strings.Contains(out, "temporary.png") || strings.Contains(out, artifact) {
		t.Fatalf("artifact leaked into model-visible output: %q", out)
	}
	held, err := os.ReadFile(filepath.Join(dir, artifact))
	if err != nil || !bytes.Equal(held, b.Bytes()) {
		t.Fatalf("stable artifact differs: err=%v", err)
	}
}

func TestViewImageExternalAlias(t *testing.T) {
	external := t.TempDir()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "x.png"), b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	resolver := NewPathResolver()
	token := "__reasonix_external_folder/test/Images"
	resolver.RegisterReadRoot(token, external)
	ts := (Workspace{Dir: t.TempDir(), ReadPaths: resolver}).Tools("view_image")
	for _, name := range []string{"x.png", "missing.png"} {
		out, _, err := ts[0].(tool.ImageTool).ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": token + "/" + name}))
		if name == "x.png" && err != nil {
			t.Fatal(err)
		}
		if err != nil {
			out += err.Error()
		}
		if strings.Contains(out, external) || !strings.Contains(out, token) {
			t.Fatalf("alias not preserved: %s", out)
		}
	}
}

func TestViewImageModelDimensions(t *testing.T) {
	for _, tc := range []struct {
		name               string
		w, h, wantW, wantH int
	}{
		{"4K", 3840, 2160, 3840, 2160},
		{"boundary", 4096, 64, 4096, 64},
		{"landscape", 5120, 160, 4096, 128},
		{"portrait", 160, 5120, 128, 4096},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var b bytes.Buffer
			if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, tc.w, tc.h))); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "in.png"), b.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			view := (Workspace{Dir: dir}).Tools("view_image")[0].(tool.ArtifactImageTool)
			_, images, artifact, err := view.ExecuteWithImageArtifact(context.Background(), argsJSON(t, map[string]any{"path": "in.png"}))
			if err != nil || len(images) != 1 {
				t.Fatalf("images=%d err=%v", len(images), err)
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(images[0], "data:image/png;base64,"))
			if err != nil {
				t.Fatal(err)
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
			if err != nil || cfg.Width != tc.wantW || cfg.Height != tc.wantH {
				t.Fatalf("got %dx%d, want %dx%d, err=%v", cfg.Width, cfg.Height, tc.wantW, tc.wantH, err)
			}
			if tc.w == tc.wantW && tc.h == tc.wantH && !bytes.Equal(raw, b.Bytes()) {
				t.Fatal("in-budget image was re-encoded")
			}
			original, err := os.ReadFile(filepath.Join(dir, artifact))
			if err != nil || !bytes.Equal(original, b.Bytes()) {
				t.Fatalf("original not preserved: %v", err)
			}
		})
	}
}

func TestViewImageFileLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "size.png")
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	view := (Workspace{Dir: dir}).Tools("view_image")[0].(tool.ImageTool)
	for _, size := range []int64{(3 << 20) + 1, (32 << 20) + 1} {
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
		_, images, err := view.ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": "size.png"}))
		if size > 32<<20 {
			if err == nil || len(images) != 0 {
				t.Fatal("accepted image over 32 MiB")
			}
		} else if err != nil || len(images) != 1 {
			t.Fatalf("image over 3 MiB failed: %v", err)
		}
	}
}
