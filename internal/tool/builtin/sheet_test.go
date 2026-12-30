package builtin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reasonix/internal/tool"
	"strings"
	"testing"

	"github.com/gen2brain/webp"
)

func TestSheetPagination(t *testing.T) {
	for _, tc := range []struct{ n, pages int }{{1, 1}, {6, 1}, {7, 2}, {20, 4}, {60, 10}} {
		sizes := make([]image.Point, tc.n)
		for i := range sizes {
			sizes[i] = image.Pt(1920, 1080)
		}
		grids, err := planSheets(sheetOptions{}, sizes, 90, false)
		if err != nil || len(grids) != tc.pages {
			t.Fatalf("%d frames: %#v, %v", tc.n, grids, err)
		}
		total := 0
		for _, g := range grids {
			if g.first != total || g.count > 6 || g.count < tc.n/tc.pages || g.canvas.X > 4096 || g.canvas.Y > 4096 {
				t.Fatal(g)
			}
			total += g.count
		}
		if total != tc.n {
			t.Fatal(total)
		}
	}
	l, err := bestGrid(sheetOptions{}, image.Pt(200, 200), 60, 0, 10, false)
	if err != nil || l.rows != 2 || l.cols != 5 {
		t.Fatalf("expected 2 rows x 5 columns for a tie: %+v", l)
	}
	sizes := make([]image.Point, 30)
	for i := range sizes {
		sizes[i] = image.Pt(1920, 1080)
	}
	g, err := planSheets(sheetOptions{Scale: 1}, sizes, 96, true)
	if err != nil || len(g) != 5 || g[0].scale != 1 || g[0].count != 6 {
		t.Fatalf("manual: %v %v", g, err)
	}
}

func TestSheetMergeOrderAndCrop(t *testing.T) {
	dir := t.TempDir()
	for i, name := range []string{"red.png", "green.png"} {
		img := image.NewRGBA(image.Rect(0, 0, 128+i*40, 72))
		for y := 0; y < 72; y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				img.SetRGBA(x, y, color.RGBA{uint8(200 - i*200), uint8(i * 200), uint8(x), 255})
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	w := Workspace{Dir: dir}
	toolFor := func(w Workspace) tool.ArtifactImageTool { return w.Tools("merge_images")[0].(tool.ArtifactImageTool) }
	args := json.RawMessage(`{"imagePaths":["red.png","green.png"],"columnCount":2,"scale":1,"crop":{"x":8,"y":0,"width":120,"height":60},"showBorder":true}`)
	text, images, artifact, err := toolFor(w).ExecuteWithImageArtifact(context.Background(), args)
	if err != nil || len(images) != 1 || !strings.Contains(text, "[2,125,24,120,60,168,72]") {
		t.Fatalf("%s %v", text, err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(images[0], "data:image/webp;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(dir, artifact))
	if err != nil || !bytes.Equal(saved, raw) {
		t.Fatal("archive differs")
	}
	img, err := webp.Decode(bytes.NewReader(raw))
	if err != nil || img.Bounds().Size() != image.Pt(245, 84) {
		t.Fatal(err)
	}
	for x := 120; x < 125; x++ {
		for y := 0; y < 84; y++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0 {
				t.Fatal("opaque gutter")
			}
		}
	}
	// 有损 webp 会挪动像素值，这里只要求落在容差内。
	if r, _, b, _ := img.At(0, 24).RGBA(); r>>8 < 180 || r>>8 > 220 || b>>8 > 40 {
		t.Fatalf("crop or order r=%d b=%d", r>>8, b>>8)
	}
	if _, g, _, _ := img.At(125, 24).RGBA(); g>>8 < 180 || g>>8 > 220 {
		t.Fatal("second image")
	}
	w.ForbidReadRoots = []string{dir}
	if _, _, _, err := toolFor(w).ExecuteWithImageArtifact(context.Background(), args); err == nil {
		t.Fatal("forbidden image")
	}
}

func TestSheetVideoSampleAndPage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "clip"), []byte{1}, 0600); err != nil {
		t.Fatal(err)
	}
	var times []float64
	closed := 0
	SetVideoReader(func(ctx context.Context, p string) (*VideoReader, error) {
		return &VideoReader{Size: image.Pt(640, 360), Duration: 10, Close: func() { closed++ }, Frame: func(_ context.Context, sec float64, r image.Rectangle, size image.Point) (image.Image, error) {
			times = append(times, sec)
			return image.NewGray(image.Rectangle{Max: size}), nil
		}}, nil
	})
	defer SetVideoReader(nil)
	v := (Workspace{Dir: dir}).Tools("view_video")[0].(tool.ArtifactImageTool)
	out, images, _, err := v.ExecuteWithImageArtifact(context.Background(), json.RawMessage(`{"videoPath":"clip"}`))
	if err != nil || len(images) != 1 || closed != 1 || len(times) != 20 || times[0] != 0 || times[19] != 9.5 || !strings.Contains(out, "[1,") {
		t.Fatalf("%v %v %s", times, err, out)
	}
	times = nil
	out, images, _, err = v.ExecuteWithImageArtifact(context.Background(), json.RawMessage(`{"videoPath":"clip","startSecond":0.5,"duration":5,"scale":0.5,"columnCount":5,"showBorder":true}`))
	if err != nil || len(images) != 1 || !strings.Contains(out, "[10,5,1300,233,320,180]") {
		t.Fatalf("%s %v", out, err)
	}
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(images[0], "data:image/webp;base64,"))
	img, err := webp.Decode(bytes.NewReader(raw))
	if err != nil || img.Bounds().Size() != image.Pt(1620, 413) {
		t.Fatal(err)
	}
	for y := 0; y < 413; y++ {
		for x := 0; x < 1620; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			gap := x%325 >= 320 || y%209 >= 204
			if gap != (a == 0) {
				t.Fatalf("alpha at %d,%d", x, y)
			}
		}
	}
	for _, bad := range []string{`"blockSecond":0`, `"scale":-1`, `"startSecond":11`, `"duration":-1`, `"page":100`, `"crop":{"width":641,"height":20}`} {
		if _, _, _, err := v.ExecuteWithImageArtifact(context.Background(), json.RawMessage(`{"videoPath":"clip",`+bad+"}")); err == nil {
			t.Fatal(bad)
		}
	}
	if closed != 8 {
		t.Fatal("reader leak")
	}
}

func TestSheetPortraitOverview(t *testing.T) {
	sizes := make([]image.Point, 77)
	for i := range sizes {
		sizes[i] = image.Pt(1200, 2670)
	}
	// 自动缩放有 300px 最小宽度下限，竖屏 77 帧按每页 7 帧分页。
	for _, tc := range []struct{ n, pages int }{{5, 1}, {10, 1}, {15, 1}, {20, 1}, {30, 1}, {60, 1}, {77, 2}} {
		grids, err := planSheets(sheetOptions{}, sizes[:tc.n], 96, true)
		if err != nil || len(grids) != tc.pages {
			t.Fatalf("n=%d pages=%d want=%d: %v %v", tc.n, len(grids), tc.pages, grids, err)
		}
		first := 0
		for _, g := range grids {
			// 概览用满画布：至少一条边贴近 4096。
			if g.first != first || max(g.canvas.X, g.canvas.Y) < sheetEdge*9/10 || g.canvas.X > sheetEdge || g.canvas.Y > sheetEdge {
				t.Fatal(g)
			}
			if g.scale < 0.25-1e-9 {
				t.Fatalf("n=%d scale=%v below the 300px width floor", tc.n, g.scale)
			}
			first += g.count
		}
		if first != tc.n {
			t.Fatal(first)
		}
	}
	manual, err := planSheets(sheetOptions{ColumnCount: 5}, sizes[:5], 96, true)
	if err != nil || len(manual) != 1 || manual[0].rows != 1 || manual[0].cols != 5 {
		t.Fatal(manual, err)
	}
}

func TestSheetVideoDuration(t *testing.T) {
	for _, tc := range []struct {
		duration *float64
		count    int
	}{{nil, 30}, {new(float64), 77}} {
		src := sheetSource{reader: &VideoReader{Size: image.Pt(1200, 2670), Duration: 38.054}}
		if err := src.sample(sheetInput{Duration: tc.duration}); err != nil || len(src.items) != tc.count {
			t.Fatal(err, len(src.items))
		}
		for i, item := range src.items {
			if item.second != 0.5*float64(i) {
				t.Fatal(i, item.second)
			}
		}
	}
}
