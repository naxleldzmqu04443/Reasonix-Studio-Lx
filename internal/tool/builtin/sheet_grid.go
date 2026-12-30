package builtin

import (
	"fmt"
	"image"
	"math"
)

const (
	sheetEdge   = 4096
	sheetLabel  = 24
	sheetBudget = 1_520_000
	sheetLimit  = 600

	// Video overviews trade some model-side detail for fewer sheets. Keep
	// the local PNG detailed enough to zoom in without another tool call.
	overviewPixels = 95_000
	previewPixels  = 304_000

	// 自动缩放的每帧最小宽度（像素）。按像素而不是比例：4K 素材按 0.25 比例会被
	// 强迫放大到 960px 宽，一页只剩 2 帧。低于这个宽度本地放大也看不清。
	sheetMinWidth = 300
)

type sheetCrop struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type sheetOptions struct {
	Scale       float64
	ColumnCount int
	ShowBorder  *bool
	Crop        *sheetCrop
	Page        int
}

// 5px 透明间隙默认开启，模型显式传 showBorder:false 才关闭。
func (o sheetOptions) border() bool { return o.ShowBorder == nil || *o.ShowBorder }

func (o sheetOptions) region(size image.Point) (image.Rectangle, error) {
	r := image.Rectangle{Max: size}
	if c := o.Crop; c != nil {
		if c.X < 0 || c.Y < 0 || c.Width <= 0 || c.Height <= 0 || c.X > size.X-c.Width || c.Y > size.Y-c.Height {
			return image.Rectangle{}, fmt.Errorf("crop outside %dx%d source", size.X, size.Y)
		}
		r = image.Rect(c.X, c.Y, c.X+c.Width, c.Y+c.Height)
	}
	return r, nil
}

type sheetLayout struct {
	first, count, cols, rows, gap int
	cell, canvas                  image.Point
	scale                         float64
}

func (l sheetLayout) slot(i int) image.Rectangle {
	p := image.Pt((i%l.cols)*(l.cell.X+l.gap), (i/l.cols)*(l.cell.Y+sheetLabel+l.gap))
	return image.Rectangle{Min: p, Max: p.Add(image.Pt(l.cell.X, l.cell.Y+sheetLabel))}
}

func (l sheetLayout) picture(i int, size image.Point) image.Rectangle {
	slot := l.slot(i)
	slot.Min.Y += sheetLabel
	w := min(l.cell.X, max(1, int(math.Round(float64(size.X)*l.scale))))
	h := min(l.cell.Y, max(1, int(math.Round(float64(size.Y)*l.scale))))
	p := slot.Min.Add(image.Pt((slot.Dx()-w)/2, (slot.Dy()-h)/2))
	return image.Rectangle{Min: p, Max: p.Add(image.Pt(w, h))}
}

func ceilSheet(n, d int) int { return (n + d - 1) / d }

func planSheets(o sheetOptions, sizes []image.Point, labelWidth int, video bool) ([]sheetLayout, error) {
	n := len(sizes)
	if n < 1 || n > sheetLimit || o.ColumnCount < 0 || o.ColumnCount > sheetLimit || o.Scale < 0 || o.Scale > sheetEdge || o.Page < 0 {
		return nil, fmt.Errorf("invalid scale, page, column count or source count")
	}
	gap := 0
	if o.border() {
		gap = 5
	}
	var cell image.Point
	for _, s := range sizes {
		cell.X = max(cell.X, s.X)
		cell.Y = max(cell.Y, s.Y)
	}
	capPerPage := n
	if o.Scale == 0 {
		if video {
			// 概览用满 4096 画布：300px 最小宽度的格子在画布里能放多少帧就放多少帧。
			minWidth := math.Min(float64(sheetMinWidth), float64(cell.X))
			w := int(minWidth) + gap
			h := int(math.Round(float64(cell.Y)*minWidth/float64(cell.X))) + sheetLabel + gap
			capPerPage = min(n, max(1, (sheetEdge+gap)/w)*max(1, (sheetEdge+gap)/h))
		} else {
			target := math.Min(1, 360/float64(min(cell.X, cell.Y)))
			pixels := float64(cell.X) * float64(cell.Y) * target * target
			minWidth := math.Min(float64(sheetMinWidth), float64(cell.X))
			pixels = math.Max(pixels, minWidth*minWidth*float64(cell.Y)/float64(cell.X))
			capPerPage = min(n, max(1, int(sheetBudget/pixels)))
		}
		if o.ColumnCount > 0 {
			capPerPage = min(n, max(min(o.ColumnCount, n), capPerPage))
			capPerPage = min(capPerPage, max(1, (sheetEdge+gap)/(sheetLabel+1+gap))*min(o.ColumnCount, n))
		}
	} else {
		w := max(labelWidth, int(math.Ceil(float64(cell.X)*o.Scale)))
		h := max(1, int(math.Ceil(float64(cell.Y)*o.Scale)))
		cols := max(1, (sheetEdge+gap)/(w+gap))
		if o.ColumnCount > 0 {
			cols = min(n, o.ColumnCount)
			ratio := math.Min(o.Scale, float64((sheetEdge+gap)/cols-gap)/float64(cell.X))
			h = max(1, int(math.Ceil(float64(cell.Y)*ratio)))
		}
		rows := max(1, (sheetEdge+gap)/(h+sheetLabel+gap))
		capPerPage = min(n, cols*rows)
	}
	pages := ceilSheet(n, capPerPage)
	var result []sheetLayout
	first := 0
	for page := 0; page < pages; page++ {
		count := ceilSheet(n-first, pages-page)
		if o.ColumnCount > 0 && o.Scale > 0 {
			count = min(capPerPage, n-first)
		}
		layout, err := bestGrid(o, cell, labelWidth, gap, count, video)
		if err != nil {
			return nil, err
		}
		layout.first = first
		result = append(result, layout)
		first += count
	}
	if o.Page > len(result) {
		return nil, fmt.Errorf("page exceeds pageCount %d", len(result))
	}
	return result, nil
}

func bestGrid(o sheetOptions, cell image.Point, labelWidth, gap, count int, video bool) (sheetLayout, error) {
	var best sheetLayout
	bestArea, bestShape := -1.0, math.Inf(1)
	overview := video && o.Scale == 0
	for cols := 1; cols <= count; cols++ {
		if o.ColumnCount > 0 && cols != min(count, o.ColumnCount) {
			continue
		}
		rows := ceilSheet(count, cols)
		maxW := (sheetEdge+gap)/cols - gap
		maxH := (sheetEdge+gap)/rows - gap - sheetLabel
		if maxW < labelWidth || maxH < 1 {
			continue
		}
		limit := math.Min(float64(maxW)/float64(cell.X), float64(maxH)/float64(cell.Y))
		scale := math.Min(limit, o.Scale)
		minScale := math.Min(1, float64(sheetMinWidth)/float64(cell.X))
		if o.Scale == 0 {
			if overview {
				// 概览用满 4096 画布：本地 PNG 放大能看清细节；模型侧反正统一缩到
				// 约 1024 个 image token，画布大小只影响本地清晰度。
				scale = limit
				// 300px 最小宽度优先：这组格子放不下就换更少的列。
				if scale < minScale {
					continue
				}
			} else {
				perFrame := float64(sheetBudget) / float64(cols*rows)
				budget := math.Sqrt(perFrame / float64(cell.X) / float64(cell.Y))
				scale = math.Min(limit, math.Min(1, budget))
				if scale < minScale {
					scale = math.Min(limit, minScale)
				}
			}
		}
		w := max(labelWidth, min(maxW, int(math.Round(float64(cell.X)*scale))))
		h := max(1, min(maxH, int(math.Round(float64(cell.Y)*scale))))
		canvas := image.Pt(cols*(w+gap)-gap, rows*(h+sheetLabel+gap)-gap)
		candidate := sheetLayout{count: count, cols: cols, rows: rows, gap: gap, cell: image.Pt(w, h), canvas: canvas, scale: scale}
		area := scale * scale
		if overview {
			// Compare actual rounded picture pixels, not the unrounded ratio.
			// A one-pixel rounding difference must not reward a taller grid.
			picture := candidate.picture(0, cell)
			area = float64(picture.Dx()*picture.Dy()) / float64(max(1_690_000, canvas.X*canvas.Y))
		} else if o.Scale == 0 {
			area *= math.Min(1, 1690000/float64(canvas.X*canvas.Y))
		}
		// Compare picture geometry without letting label height decide orientation.
		aspect := float64(cols*w) / float64(rows*h)
		shape := math.Max(aspect, 1/aspect)
		if shape <= 4.5 {
			shape = 1
		}
		// 概览给 0.2% 容差：让横向铺满赢过面积略高但没铺满的排布。
		tolerance := 1e-12
		if overview {
			tolerance = bestArea * 0.002
		}
		if area < bestArea-tolerance {
			continue
		}
		if math.Abs(area-bestArea) < tolerance {
			if cols*rows > best.cols*best.rows {
				continue
			}
			if cols*rows == best.cols*best.rows {
				// 视频概览：同面积同格数时选画布更大的（更接近铺满 4096）。
				if overview {
					if canvas.X*canvas.Y <= best.canvas.X*best.canvas.Y {
						continue
					}
				} else if shape > bestShape+1e-9 || math.Abs(shape-bestShape) < 1e-9 && rows >= best.rows {
					continue
				}
			}
		}
		bestArea, bestShape = area, shape
		best = candidate
	}
	if best.cols == 0 {
		return best, fmt.Errorf("too many columns for readable labels, reduce columnCount")
	}
	return best, nil
}
