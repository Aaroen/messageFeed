package chart

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

const (
	DefaultWidth  = 960
	DefaultHeight = 540
	MinWidth      = 480
	MaxWidth      = 1600
	MinHeight     = 320
	MaxHeight     = 1200
	MaxCategories = 30
	MaxSeries     = 6
)

var defaultCandidateFontPaths = []string{
	"/opt/messagefeed/assets/fonts/cjk.ttf",
	"/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf",
	"/usr/share/fonts/truetype/noto/NotoSansSC-Regular.ttf",
	"/usr/share/fonts/truetype/wqy/wqy-microhei.ttc",
}

var defaultLatinCandidateFontPaths = []string{
	"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
	"/usr/share/fonts/truetype/liberation/LiberationSans-Regular.ttf",
	"/usr/share/fonts/truetype/freefont/FreeSans.ttf",
}

var defaultSeriesPalette = []string{
	"#3B82F6", // blue
	"#F59E0B", // amber
	"#A855F7", // purple
	"#06B6D4", // cyan
	"#EC4899", // pink
	"#84CC16", // lime
}

type Series struct {
	Name      string    `json:"name"`
	Values    []float64 `json:"values"`
	Color     string    `json:"color,omitempty"`
	BarColors []string  `json:"bar_colors,omitempty"`
}

type RenderRequest struct {
	ChartType     string   `json:"chart_type"`
	Title         string   `json:"title"`
	Subtitle      string   `json:"subtitle,omitempty"`
	Footnote      string   `json:"footnote,omitempty"`
	Unit          string   `json:"unit,omitempty"`
	Theme         string   `json:"theme,omitempty"`
	Categories    []string `json:"categories"`
	Series        []Series `json:"series"`
	AutoSignColor bool     `json:"auto_sign_color,omitempty"`
	ColorScheme   string   `json:"color_scheme,omitempty"` // "cn" (red up / green down) or "us"
	ShowValues    *bool    `json:"show_values,omitempty"`
	Width         int      `json:"width,omitempty"`
	Height        int      `json:"height,omitempty"`
	FontPath      string   `json:"-"`
}

type RenderResult struct {
	PNG        []byte
	Width      int
	Height     int
	FontSource string
}

type themePalette struct {
	bg        color.RGBA
	panel     color.RGBA
	grid      color.RGBA
	axis      color.RGBA
	text      color.RGBA
	muted     color.RGBA
	redUp     color.RGBA
	greenDown color.RGBA
}

func resolveTheme(theme string) themePalette {
	if strings.EqualFold(strings.TrimSpace(theme), "light") {
		return themePalette{
			bg:        color.RGBA{250, 250, 252, 255},
			panel:     color.RGBA{255, 255, 255, 255},
			grid:      color.RGBA{226, 232, 240, 255},
			axis:      color.RGBA{148, 163, 184, 255},
			text:      color.RGBA{17, 24, 39, 255},
			muted:     color.RGBA{100, 116, 139, 255},
			redUp:     color.RGBA{220, 38, 38, 255},
			greenDown: color.RGBA{22, 163, 74, 255},
		}
	}
	return themePalette{
		bg:        color.RGBA{18, 19, 22, 255},
		panel:     color.RGBA{26, 28, 33, 255},
		grid:      color.RGBA{48, 52, 60, 255},
		axis:      color.RGBA{96, 104, 118, 255},
		text:      color.RGBA{241, 245, 249, 255},
		muted:     color.RGBA{156, 163, 175, 255},
		redUp:     color.RGBA{239, 68, 68, 255},
		greenDown: color.RGBA{34, 197, 94, 255},
	}
}

type cachedFont struct {
	font   *opentype.Font
	source string
}

type fontBundle struct {
	latin       *opentype.Font
	latinSource string
	cjk         *opentype.Font
	cjkSource   string
	sourceLabel string
}

var (
	fontCacheMu    sync.Mutex
	fontCache      = map[string]cachedFont{}
	fontWarnOnceMu sync.Mutex
	fontWarned     = map[string]struct{}{}
)

func fontHasRune(f *opentype.Font, r rune) bool {
	if f == nil {
		return false
	}
	var buf sfnt.Buffer
	idx, err := f.GlyphIndex(&buf, r)
	return err == nil && idx != 0
}

func loadFirstValidFont(candidates []string) (*opentype.Font, string) {
	for _, path := range candidates {
		if strings.HasSuffix(strings.ToLower(path), ".ttc") {
			continue
		}
		fontCacheMu.Lock()
		cached, ok := fontCache[path]
		fontCacheMu.Unlock()
		if ok {
			if cached.font != nil {
				return cached.font, cached.source
			}
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) == 0 {
			fontCacheMu.Lock()
			fontCache[path] = cachedFont{}
			fontCacheMu.Unlock()
			continue
		}
		parsed, err := opentype.Parse(raw)
		if err != nil {
			fontCacheMu.Lock()
			fontCache[path] = cachedFont{}
			fontCacheMu.Unlock()
			continue
		}
		fontCacheMu.Lock()
		fontCache[path] = cachedFont{font: parsed, source: path}
		fontCacheMu.Unlock()
		return parsed, path
	}
	return nil, ""
}

func warnFontOnce(key, msg string, attrs ...any) {
	fontWarnOnceMu.Lock()
	if _, seen := fontWarned[key]; seen {
		fontWarnOnceMu.Unlock()
		return
	}
	fontWarned[key] = struct{}{}
	fontWarnOnceMu.Unlock()
	slog.Warn(msg, attrs...)
}

func loadFontBundle(explicitPath string) fontBundle {
	cjkCandidates := make([]string, 0, len(defaultCandidateFontPaths)+1)
	if trimmed := strings.TrimSpace(explicitPath); trimmed != "" {
		cjkCandidates = append(cjkCandidates, trimmed)
	}
	cjkCandidates = append(cjkCandidates, defaultCandidateFontPaths...)
	primary, primarySrc := loadFirstValidFont(cjkCandidates)

	if primary != nil && fontHasRune(primary, '0') && fontHasRune(primary, '%') && fontHasRune(primary, '中') {
		return fontBundle{
			latin:       primary,
			latinSource: primarySrc,
			cjk:         primary,
			cjkSource:   primarySrc,
			sourceLabel: filepath.Base(primarySrc),
		}
	}

	latin, latinSrc := loadFirstValidFont(defaultLatinCandidateFontPaths)
	b := fontBundle{
		latin:       latin,
		latinSource: latinSrc,
		cjk:         primary,
		cjkSource:   primarySrc,
	}
	// If primary happens to cover ASCII only, keep it as latin fallback.
	if b.latin == nil && primary != nil && fontHasRune(primary, '0') && fontHasRune(primary, '%') {
		b.latin = primary
		b.latinSource = primarySrc
		b.cjk = nil
		b.cjkSource = ""
	}
	latinLabel := "basic_ascii"
	if b.latinSource != "" {
		latinLabel = filepath.Base(b.latinSource)
	}
	switch {
	case b.latin != nil && b.cjk != nil:
		b.sourceLabel = latinLabel + "+" + filepath.Base(b.cjkSource)
	case b.cjk != nil:
		b.sourceLabel = "basic_ascii+" + filepath.Base(b.cjkSource)
	case b.latin != nil:
		b.sourceLabel = latinLabel
	default:
		b.sourceLabel = "basic_ascii"
	}

	hasDigits := fontHasRune(b.latin, '0') && fontHasRune(b.latin, '%')
	if b.latin == nil {
		warnFontOnce("missing_latin:"+b.sourceLabel, "chart latin font missing; falling back to basicfont ASCII", "font_source", b.sourceLabel)
	} else if !hasDigits {
		warnFontOnce("missing_digits:"+b.latinSource, "chart latin font missing digit or percent glyphs", "font_path", b.latinSource)
	}
	if b.cjk == nil || !fontHasRune(b.cjk, '中') {
		warnFontOnce("missing_cjk:"+b.sourceLabel, "chart CJK font missing Chinese glyphs", "font_source", b.sourceLabel)
	}
	return b
}

type compositeFace struct {
	primary       font.Face
	primaryFont   *opentype.Font
	secondary     font.Face
	secondaryFont *opentype.Font
	closePrimary  bool
	closeSecond   bool
	buf           sfnt.Buffer
}

func (c *compositeFace) pick(r rune) font.Face {
	if c.primary != nil {
		if c.primaryFont != nil {
			if idx, err := c.primaryFont.GlyphIndex(&c.buf, r); err == nil && idx != 0 {
				return c.primary
			}
		} else if r >= 0x20 && r <= 0x7E {
			return c.primary
		}
	}
	if c.secondary != nil {
		if c.secondaryFont != nil {
			if idx, err := c.secondaryFont.GlyphIndex(&c.buf, r); err == nil && idx != 0 {
				return c.secondary
			}
		} else {
			return c.secondary
		}
	}
	if c.primary != nil {
		return c.primary
	}
	return basicfont.Face7x13
}

func (c *compositeFace) Close() error {
	var firstErr error
	if c.closePrimary && c.primary != nil {
		if err := c.primary.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if c.closeSecond && c.secondary != nil {
		if err := c.secondary.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (c *compositeFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	return c.pick(r).Glyph(dot, r)
}

func (c *compositeFace) GlyphBounds(r rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	return c.pick(r).GlyphBounds(r)
}

func (c *compositeFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) {
	return c.pick(r).GlyphAdvance(r)
}

func (c *compositeFace) Kern(r0, r1 rune) fixed.Int26_6 {
	f0 := c.pick(r0)
	if f0 == c.pick(r1) {
		return f0.Kern(r0, r1)
	}
	return 0
}

func (c *compositeFace) Metrics() font.Metrics {
	if c.primaryFont == nil && c.secondary != nil {
		return c.secondary.Metrics()
	}
	if c.primary != nil {
		return c.primary.Metrics()
	}
	return basicfont.Face7x13.Metrics()
}

func makeFaceFromBundle(bundle fontBundle, size float64) (font.Face, func()) {
	opts := &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull}
	if bundle.latin != nil && bundle.latin == bundle.cjk {
		if f, err := opentype.NewFace(bundle.latin, opts); err == nil {
			return f, func() { _ = f.Close() }
		}
	}
	var primaryFace font.Face = basicfont.Face7x13
	closePrimary := false
	if bundle.latin != nil {
		if f, err := opentype.NewFace(bundle.latin, opts); err == nil {
			primaryFace = f
			closePrimary = true
		}
	}
	if bundle.cjk == nil {
		return primaryFace, func() {
			if closePrimary {
				_ = primaryFace.Close()
			}
		}
	}
	secondaryFace, err := opentype.NewFace(bundle.cjk, opts)
	if err != nil {
		return primaryFace, func() {
			if closePrimary {
				_ = primaryFace.Close()
			}
		}
	}
	cf := &compositeFace{
		primary:       primaryFace,
		primaryFont:   bundle.latin,
		secondary:     secondaryFace,
		secondaryFont: bundle.cjk,
		closePrimary:  closePrimary,
		closeSecond:   true,
	}
	return cf, func() { _ = cf.Close() }
}

func parseHexColor(raw string, fallback color.RGBA) color.RGBA {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return fallback
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return fallback
	}
	return color.RGBA{
		R: uint8((v >> 16) & 0xFF),
		G: uint8((v >> 8) & 0xFF),
		B: uint8(v & 0xFF),
		A: 255,
	}
}

func validateRequest(req *RenderRequest) error {
	req.ChartType = strings.ToLower(strings.TrimSpace(req.ChartType))
	if req.ChartType == "" {
		req.ChartType = "bar"
	}
	switch req.ChartType {
	case "bar", "horizontal_bar", "line":
	default:
		return fmt.Errorf("unsupported chart_type %q (allowed: bar, horizontal_bar, line)", req.ChartType)
	}
	if len(req.Categories) == 0 {
		return fmt.Errorf("categories is required")
	}
	if len(req.Categories) > MaxCategories {
		return fmt.Errorf("too many categories (%d > %d)", len(req.Categories), MaxCategories)
	}
	if len(req.Series) == 0 {
		return fmt.Errorf("series is required")
	}
	if len(req.Series) > MaxSeries {
		return fmt.Errorf("too many series (%d > %d)", len(req.Series), MaxSeries)
	}
	for i, s := range req.Series {
		if len(s.Values) != len(req.Categories) {
			return fmt.Errorf("series[%d] values length (%d) must match categories length (%d)", i, len(s.Values), len(req.Categories))
		}
		for _, v := range s.Values {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("series[%d] contains non-finite value", i)
			}
		}
	}
	if req.Width <= 0 {
		req.Width = DefaultWidth
	}
	if req.Height <= 0 {
		req.Height = DefaultHeight
	}
	req.Width = max(MinWidth, min(MaxWidth, req.Width))
	req.Height = max(MinHeight, min(MaxHeight, req.Height))
	if req.ColorScheme == "" {
		req.ColorScheme = "cn"
	}
	return nil
}

func RenderPNG(req RenderRequest) (RenderResult, error) {
	if err := validateRequest(&req); err != nil {
		return RenderResult{}, err
	}
	pal := resolveTheme(req.Theme)
	showValues := true
	if req.ShowValues != nil {
		showValues = *req.ShowValues
	}

	bundle := loadFontBundle(req.FontPath)
	fontSrc := bundle.sourceLabel
	titleFace, closeTitle := makeFaceFromBundle(bundle, 22)
	defer closeTitle()
	subFace, closeSub := makeFaceFromBundle(bundle, 13)
	defer closeSub()
	labelFace, closeLabel := makeFaceFromBundle(bundle, 12)
	defer closeLabel()
	valFace, closeVal := makeFaceFromBundle(bundle, 11)
	defer closeVal()

	img := image.NewRGBA(image.Rect(0, 0, req.Width, req.Height))
	draw.Draw(img, img.Bounds(), &image.Uniform{pal.bg}, image.Point{}, draw.Src)

	// Panel card background
	pad := 18
	fillRoundedRect(img, pad, pad, req.Width-pad, req.Height-pad, 14, pal.panel)

	cursorY := pad + 34
	if title := strings.TrimSpace(req.Title); title != "" {
		drawTextLeft(img, titleFace, pal.text, pad+24, cursorY, title)
		cursorY += 22
	}
	if sub := strings.TrimSpace(req.Subtitle); sub != "" {
		drawTextLeft(img, subFace, pal.muted, pad+24, cursorY, sub)
		cursorY += 20
	}

	// Optional legend when multiple series and not auto sign colored single bar
	if len(req.Series) > 1 {
		lx := pad + 24
		for idx, s := range req.Series {
			c := parseHexColor(s.Color, parseHexColor(defaultSeriesPalette[idx%len(defaultSeriesPalette)], pal.text))
			drawRect(img, lx, cursorY-9, lx+12, cursorY+3, c)
			lx += 18
			name := strings.TrimSpace(s.Name)
			if name == "" {
				name = fmt.Sprintf("Series %d", idx+1)
			}
			drawTextLeft(img, labelFace, pal.muted, lx, cursorY+1, name)
			lx += measureText(labelFace, name) + 22
		}
		cursorY += 22
	}

	footerReserve := 28
	if strings.TrimSpace(req.Footnote) != "" {
		footerReserve = 44
	}
	plotTop := cursorY + 12
	plotBottom := req.Height - pad - footerReserve
	plotLeft := pad + 64
	plotRight := req.Width - pad - 32

	minV, maxV := computeValueBounds(req.Series, req.ChartType != "line")
	switch req.ChartType {
	case "horizontal_bar":
		maxLabelW := 0
		for _, cat := range req.Categories {
			if w := measureText(labelFace, cat); w > maxLabelW {
				maxLabelW = w
			}
		}
		plotLeft = min(req.Width/3, max(pad+70, pad+32+maxLabelW))
		plotRight = req.Width - pad - 72
		renderHorizontalBars(img, pal, req, plotLeft, plotTop, plotRight, plotBottom, minV, maxV, showValues, labelFace, valFace)
	case "line":
		renderLines(img, pal, req, plotLeft, plotTop, plotRight, plotBottom, minV, maxV, showValues, labelFace, valFace)
	default:
		plotBottom -= 24
		renderVerticalBars(img, pal, req, plotLeft, plotTop, plotRight, plotBottom, minV, maxV, showValues, labelFace, valFace)
	}

	if foot := strings.TrimSpace(req.Footnote); foot != "" {
		drawTextLeft(img, valFace, pal.muted, pad+24, req.Height-pad-14, foot)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return RenderResult{}, fmt.Errorf("encode png: %w", err)
	}
	return RenderResult{
		PNG:        buf.Bytes(),
		Width:      req.Width,
		Height:     req.Height,
		FontSource: fontSrc,
	}, nil
}

func computeValueBounds(series []Series, includeZero bool) (float64, float64) {
	minV, maxV := math.Inf(1), math.Inf(-1)
	for _, s := range series {
		for _, v := range s.Values {
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
	}
	if math.IsInf(minV, 1) {
		return 0, 1
	}
	if includeZero {
		if minV > 0 {
			minV = 0
		}
		if maxV < 0 {
			maxV = 0
		}
	}
	span := maxV - minV
	if span == 0 {
		pad := math.Max(1, math.Abs(maxV)*0.2)
		return minV - pad, maxV + pad
	}
	return minV - span*0.10, maxV + span*0.18
}

func resolveBarColor(pal themePalette, req RenderRequest, seriesIdx int, catIdx int, val float64) color.RGBA {
	s := req.Series[seriesIdx]
	if catIdx < len(s.BarColors) && strings.TrimSpace(s.BarColors[catIdx]) != "" {
		return parseHexColor(s.BarColors[catIdx], pal.redUp)
	}
	if req.AutoSignColor {
		isUS := strings.EqualFold(strings.TrimSpace(req.ColorScheme), "us")
		if val >= 0 {
			if isUS {
				return pal.greenDown
			}
			return pal.redUp
		}
		if isUS {
			return pal.redUp
		}
		return pal.greenDown
	}
	fallback := parseHexColor(defaultSeriesPalette[seriesIdx%len(defaultSeriesPalette)], pal.redUp)
	return parseHexColor(s.Color, fallback)
}

func formatChartValue(v float64, unit string) string {
	u := strings.TrimSpace(unit)
	if u == "%" {
		return fmt.Sprintf("%+.2f%%", v)
	}
	if math.Abs(v) >= 1000 {
		return fmt.Sprintf("%.0f%s", v, u)
	}
	if math.Abs(v-math.Round(v)) < 1e-6 {
		return fmt.Sprintf("%.0f%s", v, u)
	}
	return fmt.Sprintf("%.2f%s", v, u)
}

func renderVerticalBars(img *image.RGBA, pal themePalette, req RenderRequest, left, top, right, bottom int, minV, maxV float64, showValues bool, labelFace, valFace font.Face) {
	plotH := max(1, bottom-top)
	plotW := max(1, right-left)
	yFor := func(v float64) int {
		return bottom - int(math.Round(((v-minV)/(maxV-minV))*float64(plotH)))
	}
	ticks := 4
	for i := 0; i <= ticks; i++ {
		val := minV + (maxV-minV)*float64(i)/float64(ticks)
		y := yFor(val)
		drawHLine(img, left, right, y, pal.grid)
		drawTextRight(img, valFace, pal.muted, left-8, y+4, formatChartValue(val, req.Unit))
	}
	zeroY := yFor(0)
	if zeroY < top {
		zeroY = top
	}
	if zeroY > bottom {
		zeroY = bottom
	}
	drawHLine(img, left, right, zeroY, pal.axis)

	nCat := len(req.Categories)
	nSer := len(req.Series)
	groupW := float64(plotW) / float64(nCat)
	innerW := groupW * 0.68
	barW := innerW / float64(nSer)
	if barW < 4 {
		barW = 4
	}
	if barW > 56 {
		barW = 56
	}
	totalGroupBarsW := barW * float64(nSer)

	for ci, cat := range req.Categories {
		groupCenter := float64(left) + groupW*(float64(ci)+0.5)
		startX := groupCenter - totalGroupBarsW/2
		for si := 0; si < nSer; si++ {
			val := req.Series[si].Values[ci]
			bx0 := int(math.Round(startX + float64(si)*barW + 1))
			bx1 := int(math.Round(startX + float64(si+1)*barW - 1))
			if bx1 <= bx0 {
				bx1 = bx0 + 2
			}
			valY := yFor(val)
			c := resolveBarColor(pal, req, si, ci, val)
			if val >= 0 {
				if zeroY-valY < 2 {
					valY = zeroY - 2
				}
				drawRect(img, bx0, valY, bx1, zeroY, c)
			} else {
				if valY-zeroY < 2 {
					valY = zeroY + 2
				}
				drawRect(img, bx0, zeroY, bx1, valY, c)
			}
			if showValues {
				lbl := formatChartValue(val, req.Unit)
				cx := (bx0 + bx1) / 2
				if val >= 0 {
					drawTextCenter(img, valFace, pal.text, cx, valY-5, lbl)
				} else {
					drawTextCenter(img, valFace, pal.text, cx, valY+13, lbl)
				}
			}
		}
		drawTextCenter(img, labelFace, pal.muted, int(math.Round(groupCenter)), bottom+18, cat)
	}
}

func renderHorizontalBars(img *image.RGBA, pal themePalette, req RenderRequest, left, top, right, bottom int, minV, maxV float64, showValues bool, labelFace, valFace font.Face) {
	plotW := max(1, right-left)
	plotH := max(1, bottom-top)
	xFor := func(v float64) int {
		return left + int(math.Round(((v-minV)/(maxV-minV))*float64(plotW)))
	}
	ticks := 4
	for i := 0; i <= ticks; i++ {
		val := minV + (maxV-minV)*float64(i)/float64(ticks)
		x := xFor(val)
		drawVLine(img, x, top, bottom, pal.grid)
		drawTextCenter(img, valFace, pal.muted, x, bottom+15, formatChartValue(val, req.Unit))
	}
	zeroX := xFor(0)
	if zeroX < left {
		zeroX = left
	}
	if zeroX > right {
		zeroX = right
	}
	drawVLine(img, zeroX, top, bottom, pal.axis)

	nCat := len(req.Categories)
	nSer := len(req.Series)
	rowH := float64(plotH) / float64(nCat)
	barH := (rowH * 0.66) / float64(nSer)
	if barH < 4 {
		barH = 4
	}
	if barH > 28 {
		barH = 28
	}
	totalH := barH * float64(nSer)

	for ci, cat := range req.Categories {
		rowCenter := float64(top) + rowH*(float64(ci)+0.5)
		drawTextRight(img, labelFace, pal.text, left-10, int(math.Round(rowCenter))+4, cat)
		startY := rowCenter - totalH/2
		for si := 0; si < nSer; si++ {
			val := req.Series[si].Values[ci]
			by0 := int(math.Round(startY + float64(si)*barH + 1))
			by1 := int(math.Round(startY + float64(si+1)*barH - 1))
			if by1 <= by0 {
				by1 = by0 + 2
			}
			valX := xFor(val)
			c := resolveBarColor(pal, req, si, ci, val)
			if val >= 0 {
				if valX-zeroX < 2 {
					valX = zeroX + 2
				}
				drawRect(img, zeroX, by0, valX, by1, c)
			} else {
				if zeroX-valX < 2 {
					valX = zeroX - 2
				}
				drawRect(img, valX, by0, zeroX, by1, c)
			}
			if showValues {
				lbl := formatChartValue(val, req.Unit)
				cy := (by0+by1)/2 + 4
				if val >= 0 {
					drawTextLeft(img, valFace, pal.text, valX+6, cy, lbl)
				} else {
					drawTextRight(img, valFace, pal.text, valX-6, cy, lbl)
				}
			}
		}
	}
}

func renderLines(img *image.RGBA, pal themePalette, req RenderRequest, left, top, right, bottom int, minV, maxV float64, showValues bool, labelFace, valFace font.Face) {
	plotW := max(1, right-left)
	plotH := max(1, bottom-top-24)
	plotBottom := top + plotH
	yFor := func(v float64) int {
		return plotBottom - int(math.Round(((v-minV)/(maxV-minV))*float64(plotH)))
	}
	ticks := 4
	for i := 0; i <= ticks; i++ {
		val := minV + (maxV-minV)*float64(i)/float64(ticks)
		y := yFor(val)
		drawHLine(img, left, right, y, pal.grid)
		drawTextRight(img, valFace, pal.muted, left-8, y+4, formatChartValue(val, req.Unit))
	}
	drawHLine(img, left, right, plotBottom, pal.axis)

	nCat := len(req.Categories)
	xFor := func(ci int) int {
		if nCat <= 1 {
			return (left + right) / 2
		}
		return left + int(math.Round(float64(plotW)*float64(ci)/float64(nCat-1)))
	}
	step := max(1, (nCat+7)/8)
	for ci, cat := range req.Categories {
		if ci%step == 0 || ci == nCat-1 {
			drawTextCenter(img, labelFace, pal.muted, xFor(ci), plotBottom+18, cat)
		}
	}

	for si, s := range req.Series {
		c := parseHexColor(s.Color, parseHexColor(defaultSeriesPalette[si%len(defaultSeriesPalette)], pal.redUp))
		for ci := 0; ci < nCat-1; ci++ {
			drawThickLine(img, float32(xFor(ci)), float32(yFor(s.Values[ci])), float32(xFor(ci+1)), float32(yFor(s.Values[ci+1])), 2.5, c)
		}
		for ci, val := range s.Values {
			px, py := xFor(ci), yFor(val)
			fillCircle(img, px, py, 3.5, c)
			if showValues && (nCat <= 10 || ci == 0 || ci == nCat-1 || ci%step == 0) {
				drawTextCenter(img, valFace, pal.text, px, py-8, formatChartValue(val, req.Unit))
			}
		}
	}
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

func fillRoundedRect(img *image.RGBA, x0, y0, x1, y1, r int, c color.RGBA) {
	drawRect(img, x0+r, y0, x1-r, y1, c)
	drawRect(img, x0, y0+r, x1, y1-r, c)
	fillCircle(img, x0+r, y0+r, float32(r), c)
	fillCircle(img, x1-r, y0+r, float32(r), c)
	fillCircle(img, x0+r, y1-r, float32(r), c)
	fillCircle(img, x1-r, y1-r, float32(r), c)
}

func fillCircle(img *image.RGBA, cx, cy int, radius float32, c color.RGBA) {
	r := int(math.Ceil(float64(radius))) + 1
	r2 := float64(radius * radius)
	for dy := -r; dy <= r; dy++ {
		for dx := -r; dx <= r; dx++ {
			if float64(dx*dx+dy*dy) <= r2 {
				x, y := cx+dx, cy+dy
				if image.Pt(x, y).In(img.Bounds()) {
					img.SetRGBA(x, y, c)
				}
			}
		}
	}
}

func drawHLine(img *image.RGBA, x0, x1, y int, c color.RGBA) {
	drawRect(img, x0, y, x1, y+1, c)
}

func drawVLine(img *image.RGBA, x, y0, y1 int, c color.RGBA) {
	drawRect(img, x, y0, x+1, y1, c)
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
