package chart

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

func truncateToWidth(face font.Face, text string, maxW int) string {
	if maxW <= 0 || measureText(face, text) <= maxW {
		return text
	}
	runes := []rune(text)
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		cand := string(runes) + "…"
		if measureText(face, cand) <= maxW {
			return cand
		}
	}
	return "…"
}

func drawRect(img *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	draw.Draw(img, image.Rect(x0, y0, x1, y1).Intersect(img.Bounds()), &image.Uniform{c}, image.Point{}, draw.Src)
}

func drawHLine(img *image.RGBA, x0, x1, y int, c color.RGBA) {
	drawRect(img, x0, y, x1, y+1, c)
}

func drawVLine(img *image.RGBA, x, y0, y1 int, c color.RGBA) {
	drawRect(img, x, y0, x+1, y1, c)
}

func drawDashedHLine(img *image.RGBA, x0, x1, y, dash, gap int, c color.RGBA) {
	if dash <= 0 {
		dash = 6
	}
	if gap <= 0 {
		gap = 4
	}
	for x := x0; x < x1; x += dash + gap {
		end := min(x+dash, x1)
		drawRect(img, x, y, end, y+1, c)
	}
}

func drawDashedVLine(img *image.RGBA, x, y0, y1, dash, gap int, c color.RGBA) {
	if dash <= 0 {
		dash = 6
	}
	if gap <= 0 {
		gap = 4
	}
	for y := y0; y < y1; y += dash + gap {
		end := min(y+dash, y1)
		drawRect(img, x, y, x+1, end, c)
	}
}

func roundedRectPath(rast *vector.Rasterizer, x0, y0, x1, y1, r float32) {
	const k = float32(0.55228475)
	rast.MoveTo(x0+r, y0)
	rast.LineTo(x1-r, y0)
	rast.CubeTo(x1-r*(1-k), y0, x1, y0+r*(1-k), x1, y0+r)
	rast.LineTo(x1, y1-r)
	rast.CubeTo(x1, y1-r*(1-k), x1-r*(1-k), y1, x1-r, y1)
	rast.LineTo(x0+r, y1)
	rast.CubeTo(x0+r*(1-k), y1, x0, y1-r*(1-k), x0, y1-r)
	rast.LineTo(x0, y0+r)
	rast.CubeTo(x0, y0+r*(1-k), x0+r*(1-k), y0, x0+r, y0)
	rast.ClosePath()
}

func fillCircleAA(img *image.RGBA, cx, cy, r float32, c color.RGBA) {
	if r <= 0 {
		return
	}
	rast := vector.NewRasterizer(img.Bounds().Dx(), img.Bounds().Dy())
	roundedRectPath(rast, cx-r, cy-r, cx+r, cy+r, r)
	rast.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{})
}

func drawThickLine(img *image.RGBA, x0, y0, x1, y1, thickness float32, c color.RGBA) {
	dx, dy := x1-x0, y1-y0
	length := float32(math.Hypot(float64(dx), float64(dy)))
	if length == 0 {
		return
	}
	nx := -dy / length * (thickness / 2)
	ny := dx / length * (thickness / 2)
	rast := vector.NewRasterizer(img.Bounds().Dx(), img.Bounds().Dy())
	rast.MoveTo(x0+nx, y0+ny)
	rast.LineTo(x1+nx, y1+ny)
	rast.LineTo(x1-nx, y1-ny)
	rast.LineTo(x0-nx, y0-ny)
	rast.ClosePath()
	rast.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{})
}

func measureText(face font.Face, text string) int {
	d := font.Drawer{Face: face}
	return d.MeasureString(text).Ceil()
}

func drawTextLeft(img *image.RGBA, face font.Face, c color.RGBA, x, y int, text string) {
	d := font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(c),
		Face: face,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(text)
}

func drawTextRight(img *image.RGBA, face font.Face, c color.RGBA, x, y int, text string) {
	w := measureText(face, text)
	drawTextLeft(img, face, c, x-w, y, text)
}

func drawTextCenter(img *image.RGBA, face font.Face, c color.RGBA, cx, y int, text string) {
	w := measureText(face, text)
	drawTextLeft(img, face, c, cx-w/2, y, text)
}
