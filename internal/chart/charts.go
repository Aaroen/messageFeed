package chart

import (
	"fmt"
	"image"
	"math"
	"strings"

	"golang.org/x/image/font"
)

func renderVerticalBars(img *image.RGBA, pal themePalette, req RenderRequest, contentLeft, top, contentRight, bottom int, axisMin, axisMax float64, ticks []float64, step float64, showValues bool, scale float64, labelFace, subLabelFace, valFace, tickFace font.Face) {
	maxTickW := 0
	for _, tv := range ticks {
		if w := measureText(tickFace, formatAxisTick(tv, step, req.Unit)); w > maxTickW {
			maxTickW = w
		}
	}
	left := contentLeft + maxTickW + int(math.Round(16*scale))
	right := contentRight

	hasSub := len(req.SubLabels) == len(req.Categories)
	labelReserve := int(math.Round(30 * scale))
	if hasSub {
		labelReserve += int(math.Round(17 * scale))
	}
	plotTop := top
	plotBottom := bottom - labelReserve
	if showValues {
		plotTop += int(math.Round(24 * scale))
		if axisMin < 0 {
			plotBottom -= int(math.Round(24 * scale))
		}
	}
	if len(req.Annotations) > 0 {
		plotTop += int(math.Round(20 * scale))
	}
	plotH := max(1, plotBottom-plotTop)
	plotW := max(1, right-left)
	yFor := func(v float64) int {
		return plotBottom - int(math.Round(((v-axisMin)/(axisMax-axisMin))*float64(plotH)))
	}

	for _, tv := range ticks {
		y := yFor(tv)
		if math.Abs(tv) <= zeroEps {
			continue
		}
		drawHLine(img, left, right, y, pal.grid)
		drawTextRight(img, tickFace, pal.muted, left-int(math.Round(12*scale)), y+int(math.Round(4*scale)), formatAxisTick(tv, step, req.Unit))
	}

	zeroY := yFor(0)
	if zeroY < plotTop {
		zeroY = plotTop
	}
	if zeroY > plotBottom {
		zeroY = plotBottom
	}
	if axisMin <= 0 && axisMax >= 0 {
		drawTextRight(img, tickFace, pal.subInk, left-int(math.Round(12*scale)), zeroY+int(math.Round(4*scale)), formatAxisTick(0, step, req.Unit))
	}
	drawRect(img, left, zeroY-1, right, zeroY+1, pal.zeroAxis)

	nCat := len(req.Categories)
	nSer := len(req.Series)
	groupW := float64(plotW) / float64(nCat)
	innerW := groupW * 0.50
	barW := innerW / float64(nSer)
	minBarW := 6.0 * scale
	maxBarW := 58.0 * scale
	if barW < minBarW {
		barW = minBarW
	}
	if barW > maxBarW {
		barW = maxBarW
	}
	gap := 3.0 * scale
	if nSer == 1 {
		gap = 0
	}
	totalGroupBarsW := barW*float64(nSer) + gap*float64(max(0, nSer-1))

	maxCatW := 0
	for _, cat := range req.Categories {
		if w := measureText(labelFace, cat); w > maxCatW {
			maxCatW = w
		}
	}
	stagger := nCat > 6 && float64(maxCatW) > groupW*0.92 && !hasSub

	barCenterX := func(ci int) int {
		groupCenter := float64(left) + groupW*(float64(ci)+0.5)
		return int(math.Round(groupCenter))
	}

	for ci, cat := range req.Categories {
		groupCenter := float64(left) + groupW*(float64(ci)+0.5)
		startX := groupCenter - totalGroupBarsW/2
		for si := 0; si < nSer; si++ {
			val := req.Series[si].Values[ci]
			bx0 := int(math.Round(startX + float64(si)*(barW+gap)))
			bx1 := int(math.Round(startX + float64(si)*(barW+gap) + barW))
			if bx1 <= bx0 {
				bx1 = bx0 + 2
			}
			valY := yFor(val)
			c := resolveBarColor(pal, req, si, ci, val)
			isZero := req.AutoSignColor && math.Abs(val) <= zeroEps
			if isZero {
				halfTick := max(1, int(math.Round(1.5*scale)))
				drawRect(img, bx0, zeroY-halfTick, bx1, zeroY+halfTick, pal.neutral)
			} else if val > 0 {
				if zeroY-valY < 2 {
					valY = zeroY - 2
				}
				drawRect(img, bx0, valY, bx1, zeroY-1, c)
			} else {
				if valY-zeroY < 2 {
					valY = zeroY + 2
				}
				drawRect(img, bx0, zeroY+1, bx1, valY, c)
			}
			if showValues {
				lbl := formatChartValue(val, req.Unit)
				cx := (bx0 + bx1) / 2
				lblColor := pal.ink
				if isZero {
					lblColor = pal.muted
				}
				if val >= 0 || isZero {
					drawTextCenter(img, valFace, lblColor, cx, valY-int(math.Round(8*scale)), lbl)
				} else {
					drawTextCenter(img, valFace, lblColor, cx, valY+int(math.Round(16*scale)), lbl)
				}
			}
		}
		catY := bottom - labelReserve + int(math.Round(22*scale))
		if stagger && ci%2 == 1 {
			catY += int(math.Round(15 * scale))
		}
		maxLabelW := int(math.Round(groupW * 1.15))
		if stagger {
			maxLabelW = int(math.Round(groupW * 1.8))
		}
		drawTextCenter(img, labelFace, pal.ink, int(math.Round(groupCenter)), catY, truncateToWidth(labelFace, cat, max(40, maxLabelW)))
		if hasSub && strings.TrimSpace(req.SubLabels[ci]) != "" {
			drawTextCenter(img, subLabelFace, pal.muted, int(math.Round(groupCenter)), catY+int(math.Round(16*scale)), truncateToWidth(subLabelFace, req.SubLabels[ci], max(40, maxLabelW)))
		}
	}

	drawReferenceLinesHorizontal(img, pal, req.ReferenceLines, left, plotTop, right, plotBottom, yFor, scale, subLabelFace)
	if len(req.Annotations) > 0 {
		drawPointAnnotations(img, pal, req.Annotations, barCenterX, yFor, req.Series, left, max(top, plotTop-int(math.Round(20*scale))), right, plotBottom, scale, subLabelFace)
	}
}

func renderHorizontalBars(img *image.RGBA, pal themePalette, req RenderRequest, contentLeft, top, contentRight, bottom int, axisMin, axisMax float64, ticks []float64, step float64, showValues bool, scale float64, labelFace, subLabelFace, valFace, tickFace font.Face) {
	hasSub := len(req.SubLabels) == len(req.Categories)
	maxCatW := 0
	for ci, cat := range req.Categories {
		if w := measureText(labelFace, cat); w > maxCatW {
			maxCatW = w
		}
		if hasSub {
			if w := measureText(subLabelFace, req.SubLabels[ci]); w > maxCatW {
				maxCatW = w
			}
		}
	}
	maxPosValW, maxNegValW := 0, 0
	if showValues {
		for _, s := range req.Series {
			for _, v := range s.Values {
				w := measureText(valFace, formatChartValue(v, req.Unit))
				if v < -zeroEps {
					if w > maxNegValW {
						maxNegValW = w
					}
				} else if w > maxPosValW {
					maxPosValW = w
				}
			}
		}
	}

	// Reserve horizontal room on the right when any row has an annotation suffix.
	maxAnnW := 0
	if len(req.Annotations) > 0 {
		for _, ann := range req.Annotations {
			if ann.CategoryIndex != nil && req.Series[ann.SeriesIndex].Values[*ann.CategoryIndex] >= -zeroEps {
				if w := measureText(subLabelFace, "· "+ann.Label); w > maxAnnW {
					maxAnnW = w
				}
			}
		}
	}

	// Flush-left category column starting at contentLeft (Datawrapper / FT ranking table layout)
	catColW := min(int(float64(contentRight-contentLeft)*0.34), max(int(math.Round(72*scale)), maxCatW))
	leftPlotPad := int(math.Round(24 * scale))
	if showValues && maxNegValW > 0 {
		leftPlotPad += maxNegValW + int(math.Round(12*scale))
	}
	rightPad := int(math.Round(12 * scale))
	if showValues && maxPosValW > 0 {
		rightPad = maxPosValW + int(math.Round(18*scale))
	}
	if maxAnnW > 0 {
		rightPad += min(int(math.Round(120*scale)), maxAnnW+int(math.Round(10*scale)))
	}
	plotLeft := contentLeft + catColW + leftPlotPad
	right := contentRight - rightPad
	if right-plotLeft < 200 {
		plotLeft = contentLeft + catColW + int(math.Round(18*scale))
		right = contentRight - int(math.Round(12*scale))
	}
	plotTop := top
	if hasReferenceLabels(req.ReferenceLines) {
		plotTop += int(math.Round(18 * scale))
	}
	plotBottom := bottom - int(math.Round(28*scale))
	plotW := max(1, right-plotLeft)
	plotH := max(1, plotBottom-plotTop)

	xFor := func(v float64) int {
		return plotLeft + int(math.Round(((v-axisMin)/(axisMax-axisMin))*float64(plotW)))
	}

	for _, tv := range ticks {
		x := xFor(tv)
		if math.Abs(tv) <= zeroEps {
			continue
		}
		drawVLine(img, x, plotTop, plotBottom, pal.grid)
		drawTextCenter(img, tickFace, pal.muted, x, plotBottom+int(math.Round(20*scale)), formatAxisTick(tv, step, req.Unit))
	}
	zeroX := xFor(0)
	if zeroX < plotLeft {
		zeroX = plotLeft
	}
	if zeroX > right {
		zeroX = right
	}
	if axisMin <= 0 && axisMax >= 0 {
		drawTextCenter(img, tickFace, pal.subInk, zeroX, plotBottom+int(math.Round(20*scale)), formatAxisTick(0, step, req.Unit))
	}
	drawRect(img, zeroX-1, plotTop, zeroX+1, plotBottom, pal.zeroAxis)

	nCat := len(req.Categories)
	nSer := len(req.Series)
	rowH := float64(plotH) / float64(nCat)
	barH := (rowH * 0.54) / float64(nSer)
	minBarH := 8.0 * scale
	maxBarH := 32.0 * scale
	if barH < minBarH {
		barH = minBarH
	}
	if barH > maxBarH {
		barH = maxBarH
	}
	gap := 3.0 * scale
	if nSer == 1 {
		gap = 0
	}
	totalH := barH*float64(nSer) + gap*float64(max(0, nSer-1))

	for ci, cat := range req.Categories {
		rowCenter := float64(plotTop) + rowH*(float64(ci)+0.5)
		if hasSub && strings.TrimSpace(req.SubLabels[ci]) != "" {
			drawTextLeft(img, labelFace, pal.ink, contentLeft, int(math.Round(rowCenter))-int(math.Round(3*scale)), truncateToWidth(labelFace, cat, catColW))
			drawTextLeft(img, subLabelFace, pal.muted, contentLeft, int(math.Round(rowCenter))+int(math.Round(13*scale)), truncateToWidth(subLabelFace, req.SubLabels[ci], catColW))
		} else {
			drawTextLeft(img, labelFace, pal.ink, contentLeft, int(math.Round(rowCenter))+int(math.Round(4.5*scale)), truncateToWidth(labelFace, cat, catColW))
		}
		startY := rowCenter - totalH/2
		for si := 0; si < nSer; si++ {
			val := req.Series[si].Values[ci]
			by0 := int(math.Round(startY + float64(si)*(barH+gap)))
			by1 := int(math.Round(startY + float64(si)*(barH+gap) + barH))
			if by1 <= by0 {
				by1 = by0 + 2
			}
			valX := xFor(val)
			c := resolveBarColor(pal, req, si, ci, val)
			isZero := req.AutoSignColor && math.Abs(val) <= zeroEps
			if isZero {
				halfTick := max(1, int(math.Round(1.5*scale)))
				drawRect(img, zeroX-halfTick, by0, zeroX+halfTick, by1, pal.neutral)
			} else if val > 0 {
				if valX-zeroX < 2 {
					valX = zeroX + 2
				}
				drawRect(img, zeroX+1, by0, valX, by1, c)
			} else {
				if zeroX-valX < 2 {
					valX = zeroX - 2
				}
				drawRect(img, valX, by0, zeroX-1, by1, c)
			}
			cy := (by0+by1)/2 + int(math.Round(4.5*scale))
			if showValues {
				lbl := formatChartValue(val, req.Unit)
				lblColor := pal.ink
				if isZero {
					lblColor = pal.muted
				}
				if val >= 0 || isZero {
					lx := valX + int(math.Round(9*scale))
					drawTextLeft(img, valFace, lblColor, lx, cy, lbl)
					if si == 0 {
						annX := lx + measureText(valFace, lbl) + int(math.Round(6*scale))
						drawHorizontalRowAnnotations(img, pal, req.Annotations, ci, annX, cy, contentRight, scale, subLabelFace)
					}
				} else {
					drawTextRight(img, valFace, lblColor, valX-int(math.Round(9*scale)), cy, lbl)
					if si == 0 {
						annX := zeroX + int(math.Round(9*scale))
						drawHorizontalRowAnnotations(img, pal, req.Annotations, ci, annX, cy, contentRight, scale, subLabelFace)
					}
				}
			} else if si == 0 {
				annX := max(valX, zeroX) + int(math.Round(9*scale))
				drawHorizontalRowAnnotations(img, pal, req.Annotations, ci, annX, cy, contentRight, scale, subLabelFace)
			}
		}
	}

	drawReferenceLinesVertical(img, pal, req.ReferenceLines, plotLeft, plotTop, right, plotBottom, xFor, scale, subLabelFace)
}

func renderLines(img *image.RGBA, pal themePalette, req RenderRequest, contentLeft, top, contentRight, bottom int, axisMin, axisMax float64, ticks []float64, step float64, showValues bool, scale float64, labelFace, subLabelFace, valFace, tickFace, legendFace font.Face) {
	maxTickW := 0
	for _, tv := range ticks {
		if w := measureText(tickFace, formatAxisTick(tv, step, req.Unit)); w > maxTickW {
			maxTickW = w
		}
	}
	left := contentLeft + maxTickW + int(math.Round(16*scale))
	nCat := len(req.Categories)
	useDirectEndLabels := len(req.Series) <= 4 && nCat >= 1

	rightReserve := int(math.Round(16 * scale))
	if useDirectEndLabels {
		maxEndW := 0
		for si, s := range req.Series {
			name := strings.TrimSpace(s.Name)
			if name == "" {
				name = fmt.Sprintf("Series %d", si+1)
			}
			valText := formatChartValue(s.Values[nCat-1], req.Unit)
			w := measureText(legendFace, name) + int(math.Round(8*scale)) + measureText(valFace, valText)
			if w > maxEndW {
				maxEndW = w
			}
		}
		rightReserve = min(int(float64(contentRight-left)*0.30), maxEndW+int(math.Round(18*scale)))
	}
	right := contentRight - rightReserve

	hasSub := len(req.SubLabels) == len(req.Categories)
	labelReserve := int(math.Round(30 * scale))
	if hasSub {
		labelReserve += int(math.Round(17 * scale))
	}
	plotTop := top + int(math.Round(18*scale))
	if len(req.Annotations) > 0 {
		plotTop += int(math.Round(24 * scale))
	}
	plotBottom := bottom - labelReserve
	plotW := max(1, right-left)
	plotH := max(1, plotBottom-plotTop)

	yFor := func(v float64) int {
		return plotBottom - int(math.Round(((v-axisMin)/(axisMax-axisMin))*float64(plotH)))
	}

	for _, tv := range ticks {
		y := yFor(tv)
		drawHLine(img, left, right, y, pal.grid)
		drawTextRight(img, tickFace, pal.muted, left-int(math.Round(12*scale)), y+int(math.Round(4*scale)), formatAxisTick(tv, step, req.Unit))
	}
	drawRect(img, left, plotBottom-1, right, plotBottom+1, pal.zeroAxis)

	drawReferenceLinesHorizontal(img, pal, req.ReferenceLines, left, plotTop, right, plotBottom, yFor, scale, subLabelFace)

	xFor := func(ci int) int {
		if nCat <= 1 {
			return (left + right) / 2
		}
		return left + int(math.Round(float64(plotW)*float64(ci)/float64(nCat-1)))
	}
	xStep := max(1, (nCat+8)/9)
	for ci, cat := range req.Categories {
		if ci%xStep == 0 || ci == nCat-1 {
			cx := xFor(ci)
			drawTextCenter(img, labelFace, pal.subInk, cx, plotBottom+int(math.Round(22*scale)), cat)
			if hasSub && strings.TrimSpace(req.SubLabels[ci]) != "" {
				drawTextCenter(img, subLabelFace, pal.muted, cx, plotBottom+int(math.Round(38*scale)), req.SubLabels[ci])
			}
		}
	}

	strokeW := float32(2.5 * scale)
	dotR := float32(3.2 * scale)
	drawDots := nCat <= 12
	drawInlineVals := showValues && nCat <= 10 && len(req.Series) <= 2

	endLabels := make([]lineEndLabel, 0, len(req.Series))
	for si, s := range req.Series {
		fallback := parseHexColor(pal.seriesPalette[si%len(pal.seriesPalette)], pal.ink)
		c := parseHexColor(s.Color, fallback)
		for ci := 0; ci < nCat-1; ci++ {
			drawThickLine(img, float32(xFor(ci)), float32(yFor(s.Values[ci])), float32(xFor(ci+1)), float32(yFor(s.Values[ci+1])), strokeW, c)
		}
		for ci, val := range s.Values {
			px, py := xFor(ci), yFor(val)
			if drawDots || ci == nCat-1 {
				fillCircleAA(img, float32(px), float32(py), dotR, c)
			}
			// Skip inline value when direct end-label or annotation already sits on this point.
			hasAnn := false
			for _, ann := range req.Annotations {
				if ann.SeriesIndex == si && ann.CategoryIndex != nil && *ann.CategoryIndex == ci {
					hasAnn = true
					break
				}
			}
			if drawInlineVals && !hasAnn && !(useDirectEndLabels && ci == nCat-1) {
				dy := -int(math.Round(11 * scale))
				if si == 1 {
					dy = int(math.Round(19 * scale))
				}
				drawTextCenter(img, valFace, pal.ink, px, py+dy, formatChartValue(val, req.Unit))
			}
		}
		if useDirectEndLabels {
			name := strings.TrimSpace(s.Name)
			if name == "" {
				name = fmt.Sprintf("Series %d", si+1)
			}
			endLabels = append(endLabels, lineEndLabel{
				seriesIdx: si,
				name:      name,
				valText:   formatChartValue(s.Values[nCat-1], req.Unit),
				color:     c,
				y:         float64(yFor(s.Values[nCat-1])),
			})
		}
	}

	if len(req.Annotations) > 0 {
		drawPointAnnotations(img, pal, req.Annotations, xFor, yFor, req.Series, left, max(top, plotTop-int(math.Round(24*scale))), right, plotBottom, scale, subLabelFace)
	}

	if useDirectEndLabels && len(endLabels) > 0 {
		resolveEndLabelCollisions(endLabels, float64(plotTop), float64(plotBottom), 18*scale)
		lx := right + int(math.Round(12*scale))
		maxAvail := max(60, contentRight-lx)
		for _, el := range endLabels {
			by := int(math.Round(el.y)) + int(math.Round(4*scale))
			valW := measureText(valFace, el.valText)
			nameText := truncateToWidth(legendFace, el.name, max(30, maxAvail-valW-int(math.Round(8*scale))))
			drawTextLeft(img, legendFace, el.color, lx, by, nameText)
			nx := lx + measureText(legendFace, nameText) + int(math.Round(8*scale))
			drawTextLeft(img, valFace, pal.ink, nx, by, el.valText)
		}
	}
}
