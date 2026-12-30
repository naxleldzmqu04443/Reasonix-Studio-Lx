package builtin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/gen2brain/webp"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"reasonix/internal/tool"
)

type sheetTool struct {
	name, workDir string
	paths         *PathResolver
	forbidRoots   []string
}

func init() {
	tool.RegisterBuiltin(sheetTool{name: "view_video"})
	tool.RegisterBuiltin(sheetTool{name: "merge_images"})
}
func (s sheetTool) Name() string { return s.name }
func (sheetTool) ReadOnly() bool { return true }
func (s sheetTool) Description() string {
	const layout = " scale/columnCount 0=auto, columnCount fixes columns; showBorder adds 5px transparent gutters (default on); page returns one 1-based page. scale/columnCount 传 0 自动，columnCount 固定列数；showBorder 加 5px 透明间隙（默认开）；page 返回第 N 页。"
	if s.name == "view_video" {
		return "Sample a local video into timestamped PNG grids (no audio). Returns JSON: pages[].grid=[rows,cols]; pages[].frames=[index,second,x,y,width,height] in PNG pixels. " +
			"duration: seconds from startSecond, default 15, 0=to end (max 600 frames). blockSecond: interval, default 0.5. " +
			"crop: {x,y,width,height} source pixels before scaling. Overviews shrink frames (77 frames/5 pages ~240px wide) - crop to read small text, HUD values or cursor detail." +
			" 按时间抽帧拼成带序号和时间戳的 PNG 网格（不含音频）。返回 JSON：pages[].grid=[行,列]，pages[].frames=[序号,秒,x,y,宽,高]（PNG 内像素）。" +
			"duration 采样秒数，默认 15，0=采到结尾（最多 600 帧）；blockSecond 采样间隔，默认 0.5；crop {x,y,width,height} 源像素坐标，缩放前裁剪。概览会把每帧缩得很小（77 帧 5 页约 240px 宽），看清小字/HUD/光标请传 crop。" + layout
	}
	return "Inspect local images together as numbered PNG grids in input order. Use view_image for individual details. 按输入顺序拼合多张本地图片，便于对比分析。" + layout
}
func (s sheetTool) Schema() json.RawMessage {
	fields := `"imagePaths":{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":600}`
	key := "imagePaths"
	if s.name == "view_video" {
		key = "videoPath"
		fields = `"videoPath":{"type":"string"},"startSecond":{"type":"number","minimum":0,"default":0},"blockSecond":{"type":"number","exclusiveMinimum":0,"default":0.5},"duration":{"type":"number","minimum":0,"default":15}`
	}
	return json.RawMessage(`{"type":"object","properties":{` + fields + `,"scale":{"type":"number","minimum":0,"maximum":4096,"default":0},"columnCount":{"type":"integer","minimum":0,"maximum":600,"default":0},"showBorder":{"type":"boolean","default":true},"crop":{"type":"object","properties":{"x":{"type":"integer"},"y":{"type":"integer"},"width":{"type":"integer"},"height":{"type":"integer"}},"required":["x","y","width","height"]},"page":{"type":"integer","minimum":1,"description":"Return one page (1-based). Omit for all."}},"required":["` + key + `"]}`)
}
func (s sheetTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	text, _, err := s.ExecuteWithImages(ctx, args)
	return text, err
}
func (s sheetTool) ExecuteWithImages(ctx context.Context, args json.RawMessage) (string, []string, error) {
	text, images, _, err := s.ExecuteWithImageArtifact(ctx, args)
	return text, images, err
}

type sheetPage struct {
	Page     int     `json:"page"`
	Size     [2]int  `json:"size"`
	Grid     [2]int  `json:"grid"`
	Scale    float64 `json:"scale"`
	Frames   [][]any `json:"frames"`
	Artifact string  `json:"artifact"`
}

var sheetFont = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(gobold.TTF) })

func sheetStamp(i int, item sheetItem) string {
	str := "(" + strconv.Itoa(i+1) + ")"
	if item.path == "" {
		sec := strconv.FormatFloat(math.Round(item.second*1e6)/1e6, 'f', -1, 64)
		if !strings.Contains(sec, ".") {
			sec += ".0"
		}
		str += "  " + sec + "s"
	}
	return str
}

func (s sheetTool) ExecuteWithImageArtifact(ctx context.Context, args json.RawMessage) (string, []string, string, error) {
	var in sheetInput
	if err := json.Unmarshal(args, &in); err != nil {
		return "", nil, "", fmt.Errorf("invalid sheet arguments: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", nil, "", err
	}
	src, err := s.source(ctx, in)
	if err != nil {
		return "", nil, "", err
	}
	if src.reader != nil {
		defer src.reader.Close()
	}
	ft, err := sheetFont()
	if err != nil {
		return "", nil, "", err
	}
	face, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: 16, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return "", nil, "", err
	}
	defer face.Close()
	labelWidth := 0
	sizes := make([]image.Point, len(src.items))
	for i, item := range src.items {
		sizes[i] = item.crop.Size()
		labelWidth = max(labelWidth, 18+font.MeasureString(face, sheetStamp(i, item)).Ceil())
	}
	plans, err := planSheets(in.sheetOptions, sizes, labelWidth, src.reader != nil)
	if err != nil {
		return "", nil, "", err
	}
	result := map[string]any{"kind": s.name, "pageCount": len(plans), "crop": in.Crop}
	if v := src.reader; v != nil {
		result["frameFields"] = []string{"index", "second", "x", "y", "width", "height"}
		result["frameCount"] = len(src.items)
		result["resolution"] = [2]int{v.Size.X, v.Size.Y}
		result["duration"] = v.Duration
		result["blockSecond"] = src.step
		result["startSecond"] = in.StartSecond
	} else {
		result["frameFields"] = []string{"index", "x", "y", "width", "height", "originalWidth", "originalHeight"}
		result["imageCount"] = len(src.items)
	}
	var pages []sheetPage
	var images []string
	var total int
	for i, grid := range plans {
		if in.Page != 0 && i+1 != in.Page {
			continue
		}
		page, raw, err := src.render(ctx, face, grid)
		if err != nil {
			return "", nil, "", err
		}
		if err := ctx.Err(); err != nil {
			return "", nil, "", err
		}
		if len(raw) > viewImageMaxBytes {
			return "", nil, "", fmt.Errorf("page %d exceeds 32 MiB, use a smaller scale or crop", i+1)
		}
		if total+len(raw) > viewImageMaxBytes {
			result["nextPage"] = i + 1
			break
		}
		total += len(raw)
		artifact, err := archiveImage(s.workDir, "sheet", raw, "image/webp")
		if err != nil {
			return "", nil, "", fmt.Errorf("archive page: %w", err)
		}
		page.Page = i + 1
		page.Artifact = filepath.ToSlash(artifact)
		pages = append(pages, page)
		images = append(images, "data:image/webp;base64,"+base64.StdEncoding.EncodeToString(raw))
	}
	result["pages"] = pages
	data, err := json.Marshal(result)
	if err != nil {
		return "", nil, "", err
	}
	return string(data), images, filepath.FromSlash(pages[0].Artifact), nil
}

func (src sheetSource) render(ctx context.Context, face font.Face, l sheetLayout) (sheetPage, []byte, error) {
	page := sheetPage{Size: [2]int{l.canvas.X, l.canvas.Y}, Grid: [2]int{l.rows, l.cols}, Scale: math.Round(l.scale*1e9) / 1e9}
	canvas := image.NewRGBA(image.Rectangle{Max: l.canvas})
	bar := image.NewUniform(color.RGBA{0x22, 0x28, 0x31, 255})
	d := font.Drawer{Dst: canvas, Src: image.White, Face: face}
	for i := 0; i < l.count; i++ {
		if err := ctx.Err(); err != nil {
			return page, nil, err
		}
		index := l.first + i
		item := src.items[index]
		slot := l.slot(i)
		header := slot
		header.Max.Y = header.Min.Y + sheetLabel
		draw.Draw(canvas, header, bar, image.Point{}, draw.Src)
		d.Dot = fixed.P(header.Min.X+9, header.Min.Y+18)
		d.DrawString(sheetStamp(index, item))
		r := l.picture(i, item.crop.Size())
		if err := src.draw(ctx, canvas, r, item); err != nil {
			return page, nil, fmt.Errorf("frame %d: %w", index+1, err)
		}
		fields := []any{index + 1}
		if src.reader != nil {
			fields = append(fields, math.Round(item.second*1e9)/1e9)
		}
		fields = append(fields, r.Min.X, r.Min.Y, r.Dx(), r.Dy())
		if src.reader == nil {
			fields = append(fields, item.original.X, item.original.Y)
		}
		page.Frames = append(page.Frames, fields)
	}
	var buf bytes.Buffer
	// webp q90 有损：4096 画布 5MB 的 PNG 压到 0.5MB 上下，请求体不再撞 Cloudflare 上限。
	if err := webp.Encode(&buf, canvas, webp.Options{Quality: 90, Method: 4}); err != nil {
		return page, nil, err
	}
	return page, buf.Bytes(), nil
}
