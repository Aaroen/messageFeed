package chart

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"

	"golang.org/x/image/font"
)

func RenderPNG(req RenderRequest) (RenderResult, error) {
	if err := validateRequest(&req); err != nil {
		return RenderResult{}, err
	}
	sortRequestData(&req)
	pal := resolveTheme(req.Theme)
	audit := buildVisualAudit(pal, req)

	showValues := true
	if req.ShowValues != nil {
		showValues = *req.ShowValues
	}
	showSummary := len(req.Series) == 1 && (req.ChartType == "bar" || req.ChartType == "horizontal_bar")
	if req.ShowSummary != nil {
		showSummary = *req.ShowSummary
	}

	fonts := loadFontSet(req.FontPath)
	scale := math.Max(1.0, math.Min(1.6, float64(req.Width)/960.0))

	titleFace, closeTitle := makeFaceFromBundle(fonts.bold, 25*scale)
	defer closeTitle()
	subFace, closeSub := makeFaceFromBundle(fonts.regular, 13*scale)
	defer closeSub()
	summaryLabelFace, closeSummaryLabel := makeFaceFromBundle(fonts.regular, 12*scale)
	defer closeSummaryLabel()
	summaryValFace, closeSummaryVal := makeFaceFromBundle(fonts.medium, 12.5*scale)
	defer closeSummaryVal()
	legendFace, closeLegend := makeFaceFromBundle(fonts.regular, 11.8*scale)
	defer closeLegend()
	labelFace, closeLabel := makeFaceFromBundle(fonts.medium, 12.8*scale)
	defer closeLabel()
	subLabelFace, closeSubLabel := makeFaceFromBundle(fonts.regular, 10.6*scale)
	defer closeSubLabel()
	valFace, closeVal := makeFaceFromBundle(fonts.medium, 12*scale)
	defer closeVal()
	tickFace, closeTick := makeFaceFromBundle(fonts.regular, 11.2*scale)
	defer closeTick()
	footFace, closeFoot := makeFaceFromBundle(fonts.regular, 10.5*scale)
	defer closeFoot()

	img := image.NewRGBA(image.Rect(0, 0, req.Width, req.Height))
	draw.Draw(img, img.Bounds(), &image.Uniform{pal.bg}, image.Point{}, draw.Src)

	padX := int(math.Round(52 * scale))
	padTop := int(math.Round(42 * scale))
	padBottom := int(math.Round(34 * scale))
	contentLeft := padX
	contentRight := req.Width - padX

	// Editorial masthead hairline + short sharp top-left accent mark
	ruleY := padTop - int(math.Round(16*scale))
	drawHLine(img, contentLeft, contentRight, ruleY, pal.rule)
	markW := int(math.Round(44 * scale))
	markH := max(2, int(math.Round(3*scale)))
	drawRect(img, contentLeft, ruleY-markH, contentLeft+markW, ruleY, pal.topMark)

	// Right-aligned smart legend for single-series auto-sign bars (omits zero-count categories)
	headerLegendItems := buildHeaderLegendItems(pal, req, audit)
	headerLegendW := measureInlineLegend(headerLegendItems, legendFace, scale)
	titleBaselineY := padTop + int(math.Round(20*scale))
	if len(headerLegendItems) > 0 {
		drawInlineLegend(img, headerLegendItems, legendFace, pal.muted, contentRight-headerLegendW, titleBaselineY-int(math.Round(2*scale)), scale)
	}

	titleMaxW := max(200, contentRight-contentLeft-headerLegendW-int(math.Round(24*scale)))
	cursorY := titleBaselineY
	if title := strings.TrimSpace(req.Title); title != "" {
		drawTextLeft(img, titleFace, pal.ink, contentLeft, cursorY, truncateToWidth(titleFace, title, titleMaxW))
		cursorY += int(math.Round(24 * scale))
	}
	if sub := strings.TrimSpace(req.Subtitle); sub != "" {
		drawTextLeft(img, subFace, pal.muted, contentLeft, cursorY, truncateToWidth(subFace, sub, contentRight-contentLeft))
		cursorY += int(math.Round(20 * scale))
	}

	// Frameless typographic summary band between two 1px hairlines
	if showSummary {
		topRuleY := cursorY + int(math.Round(4*scale))
		drawHLine(img, contentLeft, contentRight, topRuleY, pal.rule)
		stripH := int(math.Round(38 * scale))
		textBaseY := topRuleY + stripH/2 + int(math.Round(4.5*scale))
		drawSummaryRow(img, pal, req, audit, summaryLabelFace, summaryValFace, contentLeft, contentRight, textBaseY, scale)
		botRuleY := topRuleY + stripH
		drawHLine(img, contentLeft, contentRight, botRuleY, pal.rule)
		cursorY = botRuleY + int(math.Round(22*scale))
	} else {
		cursorY += int(math.Round(10 * scale))
	}

	// Flush-left inline legend for multi-series bars, or line charts with > 4 series
	inlineSeriesItems := buildSeriesInlineLegendItems(pal, req)
	if len(inlineSeriesItems) > 0 {
		drawInlineLegend(img, inlineSeriesItems, legendFace, pal.subInk, contentLeft, cursorY, scale)
		cursorY += int(math.Round(24 * scale))
	}

	// Minimal footer with clean whitespace (no bottom rule, no redundant scheme stamp)
	footText := strings.TrimSpace(req.Footnote)
	footerReserve := int(math.Round(14 * scale))
	if footText != "" {
		footerReserve = int(math.Round(32 * scale))
		drawTextLeft(img, footFace, pal.muted, contentLeft, req.Height-padBottom+int(math.Round(4*scale)), truncateToWidth(footFace, footText, contentRight-contentLeft))
	}

	plotTop := cursorY
	plotBottom := req.Height - padBottom - footerReserve

	rawMin, rawMax := computeRawValueRange(req.Series, req.ReferenceLines, req.ChartType != "line")
	axisMin, axisMax, ticks, step := niceAxisRangeAndTicks(rawMin, rawMax, req.ChartType != "line", 5)

	switch req.ChartType {
	case "horizontal_bar":
		renderHorizontalBars(img, pal, req, contentLeft, plotTop, contentRight, plotBottom, axisMin, axisMax, ticks, step, showValues, scale, labelFace, subLabelFace, valFace, tickFace)
	case "line":
		renderLines(img, pal, req, contentLeft, plotTop, contentRight, plotBottom, axisMin, axisMax, ticks, step, showValues, scale, labelFace, subLabelFace, valFace, tickFace, legendFace)
	default:
		renderVerticalBars(img, pal, req, contentLeft, plotTop, contentRight, plotBottom, axisMin, axisMax, ticks, step, showValues, scale, labelFace, subLabelFace, valFace, tickFace)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return RenderResult{}, fmt.Errorf("encode png: %w", err)
	}
	return RenderResult{
		PNG:         buf.Bytes(),
		Width:       req.Width,
		Height:      req.Height,
		FontSource:  fonts.label,
		VisualAudit: audit,
	}, nil
}

type legendItem struct {
	label string
	c     color.RGBA
}

// buildHeaderLegendItems builds smart non-redundant legend items for single-series auto-sign bars,
// omitting any state (such as 持平) whose count is 0.
func buildHeaderLegendItems(pal themePalette, req RenderRequest, audit ChartVisualAudit) []legendItem {
	if len(req.Series) != 1 || !req.AutoSignColor || (req.ChartType != "bar" && req.ChartType != "horizontal_bar") {
		return nil
	}
	upColor := pal.redUp
	downColor := pal.greenDown
	if strings.EqualFold(strings.TrimSpace(req.ColorScheme), "us") {
		upColor = pal.greenDown
		downColor = pal.redUp
	}
	var items []legendItem
	if audit.PositiveCount > 0 {
		items = append(items, legendItem{label: "上涨", c: upColor})
	}
	if audit.NegativeCount > 0 {
		items = append(items, legendItem{label: "下跌", c: downColor})
	}
	if audit.ZeroCount > 0 {
		items = append(items, legendItem{label: "持平", c: pal.neutral})
	}
	return items
}

func buildSeriesInlineLegendItems(pal themePalette, req RenderRequest) []legendItem {
	if len(req.Series) <= 1 {
		return nil
	}
	if req.ChartType == "line" && len(req.Series) <= 4 {
		return nil
	}
	items := make([]legendItem, 0, len(req.Series))
	for idx, s := range req.Series {
		fallback := parseHexColor(pal.seriesPalette[idx%len(pal.seriesPalette)], pal.ink)
		c := parseHexColor(s.Color, fallback)
		name := strings.TrimSpace(s.Name)
		if name == "" {
			name = fmt.Sprintf("Series %d", idx+1)
		}
		items = append(items, legendItem{label: name, c: c})
	}
	return items
}

func measureInlineLegend(items []legendItem, face font.Face, scale float64) int {
	if len(items) == 0 {
		return 0
	}
	sq := max(7, int(math.Round(9*scale)))
	textGap := int(math.Round(6 * scale))
	itemGap := int(math.Round(18 * scale))
	total := 0
	for i, it := range items {
		total += sq + textGap + measureText(face, it.label)
		if i < len(items)-1 {
			total += itemGap
		}
	}
	return total
}

func drawInlineLegend(img *image.RGBA, items []legendItem, face font.Face, textColor color.RGBA, x, baseY int, scale float64) {
	sq := max(7, int(math.Round(9*scale)))
	textGap := int(math.Round(6 * scale))
	itemGap := int(math.Round(18 * scale))
	for _, it := range items {
		drawRect(img, x, baseY-sq+1, x+sq, baseY+1, it.c)
		x += sq + textGap
		drawTextLeft(img, face, textColor, x, baseY+1, it.label)
		x += measureText(face, it.label) + itemGap
	}
}

type summarySpan struct {
	text string
	c    color.RGBA
	bold bool
}

func drawSummaryRow(img *image.RGBA, pal themePalette, req RenderRequest, audit ChartVisualAudit, labelFace, valFace font.Face, leftX, rightX, baseY int, scale float64) {
	if custom := strings.TrimSpace(req.SummaryText); custom != "" {
		drawTextLeft(img, labelFace, pal.subInk, leftX, baseY, truncateToWidth(labelFace, custom, max(100, rightX-leftX)))
		return
	}
	if len(req.Series) == 0 || len(req.Series[0].Values) == 0 {
		return
	}
	vals := req.Series[0].Values
	maxIdx, minIdx := 0, 0
	sum := 0.0
	for i, v := range vals {
		sum += v
		if v > vals[maxIdx] {
			maxIdx = i
		}
		if v < vals[minIdx] {
			minIdx = i
		}
	}
	avg := sum / float64(len(vals))
	maxColor, minColor, avgColor := pal.ink, pal.ink, pal.ink
	maxTitle, minTitle := "最高 ", "最低 "
	if req.AutoSignColor {
		maxTitle, minTitle = "领涨 ", "领跌 "
		maxColor = signColor(pal, req.ColorScheme, vals[maxIdx])
		minColor = signColor(pal, req.ColorScheme, vals[minIdx])
		avgColor = signColor(pal, req.ColorScheme, avg)
	}

	var distParts []string
	if audit.PositiveCount > 0 {
		distParts = append(distParts, fmt.Sprintf("%d 涨", audit.PositiveCount))
	}
	if audit.ZeroCount > 0 {
		distParts = append(distParts, fmt.Sprintf("%d 平", audit.ZeroCount))
	}
	if audit.NegativeCount > 0 {
		distParts = append(distParts, fmt.Sprintf("%d 跌", audit.NegativeCount))
	}
	distText := strings.Join(distParts, " · ")
	if distText == "" {
		distText = "—"
	}

	gap := int(math.Round(28 * scale))
	groups := [][]summarySpan{
		{
			{text: maxTitle, c: pal.muted},
			{text: req.Categories[maxIdx] + " ", c: pal.ink, bold: true},
			{text: formatChartValue(vals[maxIdx], req.Unit), c: maxColor, bold: true},
		},
		{
			{text: minTitle, c: pal.muted},
			{text: req.Categories[minIdx] + " ", c: pal.ink, bold: true},
			{text: formatChartValue(vals[minIdx], req.Unit), c: minColor, bold: true},
		},
		{
			{text: "分布 ", c: pal.muted},
			{text: distText, c: pal.subInk, bold: true},
		},
		{
			{text: "均值 ", c: pal.muted},
			{text: formatChartValue(avg, req.Unit), c: avgColor, bold: true},
		},
	}

	x := leftX
	for gi, g := range groups {
		gw := 0
		for _, sp := range g {
			f := labelFace
			if sp.bold {
				f = valFace
			}
			gw += measureText(f, sp.text)
		}
		if gi > 0 && x+gw > rightX {
			break
		}
		for _, sp := range g {
			f := labelFace
			if sp.bold {
				f = valFace
			}
			drawTextLeft(img, f, sp.c, x, baseY, sp.text)
			x += measureText(f, sp.text)
		}
		x += gap
	}
}

func refLineDashed(ref ReferenceLine) bool {
	if ref.Dashed == nil {
		return true
	}
	return *ref.Dashed
}

func hasReferenceLabels(refs []ReferenceLine) bool {
	for _, ref := range refs {
		if strings.TrimSpace(ref.Label) != "" {
			return true
		}
	}
	return false
}

func drawReferenceLinesHorizontal(img *image.RGBA, pal themePalette, refs []ReferenceLine, left, top, right, bottom int, yFor func(float64) int, scale float64, face font.Face) {
	dash := max(4, int(math.Round(6*scale)))
	gap := max(3, int(math.Round(4*scale)))
	padX := int(math.Round(4 * scale))
	for _, ref := range refs {
		y := yFor(ref.Value)
		if y < top || y > bottom {
			continue
		}
		c := parseHexColor(ref.Color, pal.muted)
		if refLineDashed(ref) {
			drawDashedHLine(img, left, right, y, dash, gap, c)
		} else {
			drawHLine(img, left, right, y, c)
		}
		lbl := strings.TrimSpace(ref.Label)
		if lbl == "" {
			continue
		}
		w := measureText(face, lbl)
		lx := right - w - padX
		if lx < left+padX {
			lx = left + padX
		}
		baseY := y - int(math.Round(5*scale))
		if baseY-int(math.Round(12*scale)) < top {
			baseY = y + int(math.Round(14*scale))
		}
		// Tight background mask (no border) keeps label legible over bars/lines without pill clutter.
		drawRect(img, lx-padX, baseY-int(math.Round(12*scale)), lx+w+padX, baseY+int(math.Round(3*scale)), pal.bg)
		drawTextLeft(img, face, c, lx, baseY, lbl)
	}
}

func drawReferenceLinesVertical(img *image.RGBA, pal themePalette, refs []ReferenceLine, plotLeft, top, right, bottom int, xFor func(float64) int, scale float64, face font.Face) {
	dash := max(4, int(math.Round(6*scale)))
	gap := max(3, int(math.Round(4*scale)))
	for _, ref := range refs {
		x := xFor(ref.Value)
		if x < plotLeft || x > right {
			continue
		}
		c := parseHexColor(ref.Color, pal.muted)
		if refLineDashed(ref) {
			drawDashedVLine(img, x, top, bottom, dash, gap, c)
		} else {
			drawVLine(img, x, top, bottom, c)
		}
		lbl := strings.TrimSpace(ref.Label)
		if lbl == "" {
			continue
		}
		w := measureText(face, lbl)
		cx := x
		if cx-w/2 < plotLeft {
			cx = plotLeft + w/2
		}
		if cx+w/2 > right {
			cx = right - w/2
		}
		drawTextCenter(img, face, c, cx, top-int(math.Round(8*scale)), lbl)
	}
}

func drawPointAnnotations(img *image.RGBA, pal themePalette, anns []Annotation, xFor func(int) int, yFor func(float64) int, series []Series, left, top, right, bottom int, scale float64, face font.Face) {
	if len(anns) == 0 {
		return
	}
	type placedBox struct{ x0, x1, y int }
	var placed []placedBox
	dotR := float32(3.5 * scale)
	stemH := int(math.Round(16 * scale))
	rowStep := int(math.Round(15 * scale))
	pad := int(math.Round(3 * scale))

	for _, ann := range anns {
		if ann.CategoryIndex == nil || ann.SeriesIndex < 0 || ann.SeriesIndex >= len(series) {
			continue
		}
		ci := *ann.CategoryIndex
		if ci < 0 || ci >= len(series[ann.SeriesIndex].Values) {
			continue
		}
		val := series[ann.SeriesIndex].Values[ci]
		px := xFor(ci)
		py := yFor(val)
		c := parseHexColor(ann.Color, pal.ink)
		lbl := strings.TrimSpace(ann.Label)
		if lbl == "" {
			continue
		}
		w := measureText(face, lbl)
		lx := px - w/2
		if lx < left {
			lx = left
		}
		if lx+w > right {
			lx = right - w
		}

		// Try placing above point first; stagger upward or fall below when close to top or neighbor.
		above := py-stemH-int(math.Round(14*scale)) >= top
		baseY := py - stemH
		if !above {
			baseY = py + stemH + int(math.Round(10*scale))
		}
		for attempt := 0; attempt < 4; attempt++ {
			conflict := false
			for _, pb := range placed {
				if math.Abs(float64(pb.y-baseY)) < float64(rowStep) && lx < pb.x1+pad*2 && lx+w > pb.x0-pad*2 {
					conflict = true
					break
				}
			}
			if !conflict {
				break
			}
			if above && baseY-rowStep >= top {
				baseY -= rowStep
			} else if baseY+rowStep <= bottom {
				baseY += rowStep
				above = false
			}
		}

		fillCircleAA(img, float32(px), float32(py), dotR, c)
		if above {
			drawVLine(img, px, baseY+int(math.Round(4*scale)), py-int(math.Round(float64(dotR))), c)
		} else {
			drawVLine(img, px, py+int(math.Round(float64(dotR))), baseY-int(math.Round(11*scale)), c)
		}
		drawRect(img, lx-pad, baseY-int(math.Round(12*scale)), lx+w+pad, baseY+int(math.Round(3*scale)), pal.bg)
		drawTextLeft(img, face, c, lx, baseY, lbl)
		placed = append(placed, placedBox{x0: lx, x1: lx + w, y: baseY})
	}
}

func drawHorizontalRowAnnotations(img *image.RGBA, pal themePalette, anns []Annotation, ci, labelX, cy, maxRight int, scale float64, face font.Face) {
	if len(anns) == 0 {
		return
	}
	var parts []string
	textColor := pal.muted
	for _, ann := range anns {
		if ann.CategoryIndex != nil && *ann.CategoryIndex == ci {
			if lbl := strings.TrimSpace(ann.Label); lbl != "" {
				parts = append(parts, lbl)
				if strings.TrimSpace(ann.Color) != "" {
					textColor = parseHexColor(ann.Color, pal.muted)
				}
			}
		}
	}
	if len(parts) == 0 {
		return
	}
	avail := maxRight - labelX
	if avail <= int(math.Round(24*scale)) {
		return
	}
	text := truncateToWidth(face, "· "+strings.Join(parts, " / "), avail)
	drawTextLeft(img, face, textColor, labelX, cy, text)
}
