package builtin

import (
	"context"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	xdraw "golang.org/x/image/draw"
)

type VideoReader struct {
	Size     image.Point
	Duration float64
	Close    func()
	Frame    func(context.Context, float64, image.Rectangle, image.Point) (image.Image, error)
}

type openVideo func(context.Context, string) (*VideoReader, error)

var videoFactory atomic.Pointer[openVideo]

// The Electron host installs a reader before building any workspace.
func SetVideoReader(open openVideo) {
	if open == nil {
		videoFactory.Store(nil)
		return
	}
	videoFactory.Store(&open)
}
func VideoReaderAvailable() bool { return videoFactory.Load() != nil }

type sheetInput struct {
	sheetOptions
	VideoPath             string
	ImagePaths            []string
	StartSecond           float64
	Duration, BlockSecond *float64
}

type sheetItem struct {
	path     string
	original image.Point
	crop     image.Rectangle
	second   float64
}
type sheetSource struct {
	items  []sheetItem
	reader *VideoReader
	step   float64
}

func (s sheetTool) localFile(name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("missing file path")
	}
	rp := resolveReadablePath(s.workDir, name, s.paths)
	p, err := filepath.Abs(rp.Path)
	if err != nil || confineRead(s.forbidRoots, p) {
		return "", fmt.Errorf("file unavailable")
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil || confineRead(s.forbidRoots, p) {
		return "", fmt.Errorf("file unavailable")
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("expected a regular local file")
	}
	return p, nil
}

func (s sheetTool) source(ctx context.Context, in sheetInput) (sheetSource, error) {
	var src sheetSource
	if s.name == "view_video" {
		path, err := s.localFile(in.VideoPath)
		if err != nil {
			return src, err
		}
		factory := videoFactory.Load()
		if factory == nil {
			return src, fmt.Errorf("view_video requires the desktop video reader")
		}
		v, err := (*factory)(ctx, path)
		if err != nil {
			return src, err
		}
		src.reader = v
		if err = src.sample(in); err != nil {
			v.Close()
			return sheetSource{}, err
		}
		return src, nil
	}
	if len(in.ImagePaths) == 0 || len(in.ImagePaths) > sheetLimit {
		return src, fmt.Errorf("expected 1 to %d imagePaths", sheetLimit)
	}
	for i, name := range in.ImagePaths {
		if err := ctx.Err(); err != nil {
			return src, err
		}
		path, err := s.localFile(name)
		if err != nil {
			return src, fmt.Errorf("imagePaths[%d]: %w", i, err)
		}
		f, size, err := openSheetImage(path)
		if err != nil {
			return src, fmt.Errorf("imagePaths[%d]: %w", i, err)
		}
		f.Close()
		crop, err := in.region(size)
		if err != nil {
			return src, fmt.Errorf("imagePaths[%d]: %w", i, err)
		}
		src.items = append(src.items, sheetItem{path: path, original: size, crop: crop})
	}
	return src, nil
}

func (src *sheetSource) sample(in sheetInput) error {
	v := src.reader
	if v.Size.X <= 0 || v.Size.Y <= 0 || v.Size.X > 65536 || v.Size.Y > 65536 || v.Duration <= 0 || in.StartSecond < 0 || in.StartSecond >= v.Duration {
		return fmt.Errorf("invalid video dimensions or startSecond outside video (duration %.6gs)", v.Duration)
	}
	crop, err := in.region(v.Size)
	if err != nil {
		return err
	}
	span, step := 15.0, 0.5
	if in.Duration != nil {
		span = *in.Duration
		if span == 0 {
			span = v.Duration - in.StartSecond
		}
	}
	if in.BlockSecond != nil {
		step = *in.BlockSecond
	}
	if step <= 0 || span <= 0 {
		return fmt.Errorf("blockSecond must be positive and duration nonnegative")
	}
	span = math.Min(span, v.Duration-in.StartSecond)
	count := math.Ceil(math.Nextafter(span/step, 0))
	if count > sheetLimit {
		return fmt.Errorf("more than %d samples, shorten duration or increase blockSecond", sheetLimit)
	}
	src.step = step
	for i := 0; i < max(1, int(count)); i++ {
		t := math.FMA(float64(i), step, in.StartSecond)
		if t >= v.Duration || i > 0 && t >= in.StartSecond+span {
			break
		}
		src.items = append(src.items, sheetItem{original: v.Size, crop: crop, second: t})
	}
	return nil
}

func openSheetImage(path string) (*os.File, image.Point, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, image.Point{}, fmt.Errorf("cannot read image")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > viewImageMaxBytes {
		f.Close()
		return nil, image.Point{}, fmt.Errorf("expected a regular image up to 32 MiB")
	}
	cfg, _, err := image.DecodeConfig(io.LimitReader(f, viewImageMaxBytes))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > viewImageMaxPixels {
		f.Close()
		return nil, image.Point{}, fmt.Errorf("invalid image or more than 40 million pixels")
	}
	return f, image.Pt(cfg.Width, cfg.Height), nil
}

func (src sheetSource) draw(ctx context.Context, dst *image.RGBA, r image.Rectangle, item sheetItem) error {
	if src.reader != nil {
		frame, err := src.reader.Frame(ctx, item.second, item.crop, r.Size())
		if err != nil {
			return err
		}
		if frame.Bounds().Size() != r.Size() {
			return fmt.Errorf("unexpected video frame size")
		}
		xdraw.Draw(dst, r, frame, frame.Bounds().Min, xdraw.Src)
		return nil
	}
	f, size, err := openSheetImage(item.path)
	if err != nil {
		return err
	}
	defer f.Close()
	if size != item.original {
		return fmt.Errorf("image dimensions changed")
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	picture, _, err := image.Decode(io.LimitReader(f, viewImageMaxBytes))
	if err != nil {
		return fmt.Errorf("invalid image: %w", err)
	}
	if item.crop.Size() == r.Size() {
		xdraw.Draw(dst, r, picture, item.crop.Min, xdraw.Src)
	} else {
		xdraw.CatmullRom.Scale(dst, r, picture, item.crop, xdraw.Src, nil)
	}
	return nil
}
