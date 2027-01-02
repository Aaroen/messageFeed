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
	"sort"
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
	DefaultWidth  = 1440
	DefaultHeight = 860
	MinWidth      = 640
	MaxWidth      = 2000
	MinHeight     = 400
	MaxHeight     = 1800
	MaxCategories = 30
	MaxSeries     = 6
	zeroEps       = 1e-9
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

var defaultBoldLatinCandidateFontPaths = []string{
	"/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
	"/usr/share/fonts/truetype/liberation/LiberationSans-Bold.ttf",
	"/usr/share/fonts/truetype/freefont/FreeSansBold.ttf",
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
	SubLabels     []string `json:"sub_labels,omitempty"`
	Series        []Series `json:"series"`
	AutoSignColor bool     `json:"auto_sign_color,omitempty"`
	ColorScheme   string   `json:"color_scheme,omitempty"` // "cn" (red up / green down) or "us"
	Sort          string   `json:"sort,omitempty"`         // "none" | "desc" | "asc"
	ShowValues    *bool    `json:"show_values,omitempty"`
	ShowSummary   *bool    `json:"show_summary,omitempty"`
	SummaryText   string   `json:"summary_text,omitempty"`
	Width         int      `json:"width,omitempty"`
	Height        int      `json:"height,omitempty"`
	FontPath      string   `json:"-"`
}

type ChartBarAudit struct {
	Category  string  `json:"category"`
	Value     float64 `json:"value"`
	ColorHex  string  `json:"color_hex"`
	ColorName string  `json:"color_name"`
}

type ChartVisualAudit struct {
	ColorScheme   string          `json:"color_scheme"`
	PositiveCount int             `json:"positive_count"`
	ZeroCount     int             `json:"zero_count"`
	NegativeCount int             `json:"negative_count"`
	Bars          []ChartBarAudit `json:"bars,omitempty"`
}

type RenderResult struct {
	PNG         []byte
	Width       int
	Height      int
	FontSource  string
	VisualAudit ChartVisualAudit
}

type themePalette struct {
	bg        color.RGBA
	panel     color.RGBA
	border    color.RGBA
	grid      color.RGBA
	axis      color.RGBA
	zeroAxis  color.RGBA
	rowAlt    color.RGBA
	summaryBg color.RGBA
	text      color.RGBA
	subText   color.RGBA
	muted     color.RGBA
	redUp     color.RGBA
	greenDown color.RGBA
	neutral   color.RGBA
	accent    color.RGBA
	isLight   bool
}

func resolveTheme(theme string, autoSign bool, colorScheme string) themePalette {
	isUS := strings.EqualFold(strings.TrimSpace(colorScheme), "us")
	if strings.EqualFold(strings.TrimSpace(theme), "light") {
		p := themePalette{
			bg:        color.RGBA{241, 245, 249, 255},
			panel:     color.RGBA{255, 255, 255, 255},
			border:    color.RGBA{203, 213, 225, 255},
			grid:      color.RGBA{226, 232, 240, 255},
			axis:      color.RGBA{148, 163, 184, 255},
			zeroAxis:  color.RGBA{71, 85, 105, 255},
			rowAlt:    color.RGBA{248, 250, 252, 255},
			summaryBg: color.RGBA{248, 250, 252, 255},
			text:      color.RGBA{15, 23, 42, 255},
			subText:   color.RGBA{51, 65, 85, 255},
			muted:     color.RGBA{100, 116, 139, 255},
			redUp:     color.RGBA{220, 38, 38, 255},
			greenDown: color.RGBA{22, 163, 74, 255},
			neutral:   color.RGBA{100, 116, 139, 255},
			accent:    color.RGBA{59, 130, 246, 255},
			isLight:   true,
		}
		if autoSign {
			if isUS {
				p.accent = p.greenDown
			} else {
				p.accent = p.redUp
			}
		}
		return p
	}
	p := themePalette{
		bg:        color.RGBA{11, 13, 17, 255},
		panel:     color.RGBA{19, 22, 28, 255},
		border:    color.RGBA{38, 43, 54, 255},
		grid:      color.RGBA{34, 39, 49, 255},
		axis:      color.RGBA{71, 85, 105, 255},
		zeroAxis:  color.RGBA{148, 163, 184, 255},
		rowAlt:    color.RGBA{24, 28, 36, 255},
		summaryBg: color.RGBA{25, 30, 40, 255},
		text:      color.RGBA{248, 250, 252, 255},
		subText:   color.RGBA{203, 213, 225, 255},
		muted:     color.RGBA{148, 163, 184, 255},
		redUp:     color.RGBA{240, 68, 56, 255},
		greenDown: color.RGBA{23, 178, 106, 255},
		neutral:   color.RGBA{100, 116, 139, 255},
		accent:    color.RGBA{59, 130, 246, 255},
		isLight:   false,
	}
	if autoSign {
		if isUS {
			p.accent = p.greenDown
		} else {
			p.accent = p.redUp
		}
	}
	return p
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

func loadBoldFontBundle(regular fontBundle) fontBundle {
	boldLatin, boldSrc := loadFirstValidFont(defaultBoldLatinCandidateFontPaths)
	if boldLatin == nil {
		return regular
	}
	b := fontBundle{
		latin:       boldLatin,
		latinSource: boldSrc,
		cjk:         regular.cjk,
		cjkSource:   regular.cjkSource,
	}
	if b.cjk != nil {
		b.sourceLabel = filepath.Base(boldSrc) + "+" + filepath.Base(b.cjkSource)
	} else {
		b.sourceLabel = filepath.Base(boldSrc)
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

func colorHex(c color.RGBA) string {
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
}

func classifyColorName(c color.RGBA, pal themePalette) string {
	switch c {
	case pal.redUp:
		return "red"
	case pal.greenDown:
		return "green"
	case pal.neutral:
		return "neutral_gray"
	}
	if c.R >= 180 && c.G < 110 && c.B < 110 {
		return "red"
	}
	if c.G >= 140 && c.R < 100 && c.B < 140 {
		return "green"
	}
	if math.Abs(float64(c.R)-float64(c.G)) <= 24 && math.Abs(float64(c.G)-float64(c.B)) <= 28 {
		return "neutral_gray"
	}
	if c.B >= 170 && c.R < 100 {
		return "blue"
	}
	return colorHex(c)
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
	if len(req.SubLabels) > 0 && len(req.SubLabels) != len(req.Categories) {
		return fmt.Errorf("sub_labels length (%d) must match categories length (%d)", len(req.SubLabels), len(req.Categories))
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
	req.Sort = strings.ToLower(strings.TrimSpace(req.Sort))
	switch req.Sort {
	case "", "none", "desc", "asc":
	default:
		return fmt.Errorf("unsupported sort %q (allowed: none, desc, asc)", req.Sort)
	}
	if req.Width <= 0 {
		req.Width = DefaultWidth
	}
	if req.Height <= 0 {
		if req.ChartType == "horizontal_bar" {
			req.Height = max(720, min(1600, 320+len(req.Categories)*64))
		} else {
			req.Height = DefaultHeight
		}
	}
	req.Width = max(MinWidth, min(MaxWidth, req.Width))
	req.Height = max(MinHeight, min(MaxHeight, req.Height))
	req.ColorScheme = strings.ToLower(strings.TrimSpace(req.ColorScheme))
	if req.ColorScheme == "" {
		req.ColorScheme = "cn"
	}
	if req.ColorScheme != "cn" && req.ColorScheme != "us" {
		req.ColorScheme = "cn"
	}
	return nil
}

func sortRequestData(req *RenderRequest) {
	if (req.Sort != "desc" && req.Sort != "asc") || len(req.Categories) <= 1 || len(req.Series) == 0 {
		return
	}
	n := len(req.Categories)
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	baseVals := req.Series[0].Values
	sort.SliceStable(order, func(i, j int) bool {
		if req.Sort == "desc" {
			return baseVals[order[i]] > baseVals[order[j]]
		}
		return baseVals[order[i]] < baseVals[order[j]]
	})

	newCats := make([]string, n)
	for i, idx := range order {
		newCats[i] = req.Categories[idx]
	}
	req.Categories = newCats

	if len(req.SubLabels) == n {
		newSubs := make([]string, n)
		for i, idx := range order {
			newSubs[i] = req.SubLabels[idx]
		}
		req.SubLabels = newSubs
	}

	newSeries := make([]Series, len(req.Series))
	for si, s := range req.Series {
		vals := make([]float64, n)
		for i, idx := range order {
			vals[i] = s.Values[idx]
		}
		var barCols []string
		if len(s.BarColors) > 0 {
			barCols = make([]string, n)
			for i, idx := range order {
				if idx < len(s.BarColors) {
					barCols[i] = s.BarColors[idx]
				}
			}
		}
		newSeries[si] = Series{
			Name:      s.Name,
			Values:    vals,
			Color:     s.Color,
			BarColors: barCols,
		}
	}
	req.Series = newSeries
}

func buildVisualAudit(pal themePalette, req RenderRequest) ChartVisualAudit {
	audit := ChartVisualAudit{
		ColorScheme: req.ColorScheme,
	}
	if len(req.Series) == 0 {
		return audit
	}
	for ci, val := range req.Series[0].Values {
		switch {
		case math.Abs(val) <= zeroEps:
			audit.ZeroCount++
		case val > 0:
			audit.PositiveCount++
		default:
			audit.NegativeCount++
		}
		if req.ChartType == "bar" || req.ChartType == "horizontal_bar" {
			c := resolveBarColor(pal, req, 0, ci, val)
			audit.Bars = append(audit.Bars, ChartBarAudit{
				Category:  req.Categories[ci],
				Value:     val,
				ColorHex:  colorHex(c),
				ColorName: classifyColorName(c, pal),
			})
		}
	}
	if (req.ChartType == "bar" || req.ChartType == "horizontal_bar") && len(req.Series) > 1 && len(req.Series)*len(req.Categories) <= 60 {
		audit.Bars = nil
		for si, s := range req.Series {
			sName := strings.TrimSpace(s.Name)
			if sName == "" {
				sName = fmt.Sprintf("S%d", si+1)
			}
			for ci, val := range s.Values {
				c := resolveBarColor(pal, req, si, ci, val)
				audit.Bars = append(audit.Bars, ChartBarAudit{
					Category:  sName + ":" + req.Categories[ci],
					Value:     val,
					ColorHex:  colorHex(c),
					ColorName: classifyColorName(c, pal),
				})
			}
		}
	}
	return audit
}

func signColor(pal themePalette, scheme string, val float64) color.RGBA {
	if math.Abs(val) <= zeroEps {
		return pal.neutral
	}
	isUS := strings.EqualFold(strings.TrimSpace(scheme), "us")
	if val > 0 {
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

func resolveBarColor(pal themePalette, req RenderRequest, seriesIdx int, catIdx int, val float64) color.RGBA {
	s := req.Series[seriesIdx]
	if catIdx < len(s.BarColors) && strings.TrimSpace(s.BarColors[catIdx]) != "" {
		return parseHexColor(s.BarColors[catIdx], pal.redUp)
	}
	if req.AutoSignColor {
		return signColor(pal, req.ColorScheme, val)
	}
	fallback := parseHexColor(defaultSeriesPalette[seriesIdx%len(defaultSeriesPalette)], pal.redUp)
	return parseHexColor(s.Color, fallback)
}

func formatChartValue(v float64, unit string) string {
	if math.Abs(v) <= zeroEps {
		v = 0
	}
	u := strings.TrimSpace(unit)
	if u == "%" {
		if v == 0 {
			return "0.00%"
		}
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

func formatAxisTick(v, step float64, unit string) string {
	if math.Abs(v) <= zeroEps || math.Abs(v) < math.Max(zeroEps, step*1e-4) {
		v = 0
	}
	u := strings.TrimSpace(unit)
	decimals := 0
	if step < 1 {
		decimals = 1
	}
	if step < 0.1 {
		decimals = 2
	}
	if u == "%" {
		if v == 0 {
			return "0%"
		}
		if decimals == 0 {
			return fmt.Sprintf("%+.0f%%", v)
		}
		return fmt.Sprintf("%+.*f%%", decimals, v)
	}
	if decimals == 0 {
		return fmt.Sprintf("%.0f%s", v, u)
	}
	return fmt.Sprintf("%.*f%s", decimals, v, u)
}

func niceAxisRangeAndTicks(rawMin, rawMax float64, includeZero bool, targetTicks int) (float64, float64, []float64, float64) {
	if includeZero {
		if rawMin > 0 {
			rawMin = 0
		}
		if rawMax < 0 {
			rawMax = 0
		}
	}
	if targetTicks < 3 {
		targetTicks = 4
	}
	span := rawMax - rawMin
	if span <= zeroEps {
		base := math.Max(1, math.Abs(rawMax)*0.25)
		rawMin -= base
		rawMax += base
		span = rawMax - rawMin
	}
	rough := span / float64(targetTicks)
	exp := math.Floor(math.Log10(rough))
	mag := math.Pow(10, exp)
	candidates := []float64{0.1, 0.2, 0.25, 0.5, 1, 2, 2.5, 5, 10}
	step := mag
	for _, c := range candidates {
		cand := c * mag
		lo := math.Floor(rawMin/cand) * cand
		hi := math.Ceil(rawMax/cand) * cand
		count := int(math.Round((hi - lo) / cand))
		if cand >= rough*0.8 && count >= 3 && count <= 8 {
			step = cand
			break
		}
		if cand >= rough {
			step = cand
			break
		}
	}
	lo := math.Floor(rawMin/step) * step
	hi := math.Ceil(rawMax/step) * step
	// Avoid degenerate zero-margin ticks when raw values sit right on edge.
	if math.Abs(hi-rawMax) < step*0.18 && (rawMax > 0 || !includeZero) {
		hi += step
	}
	if math.Abs(rawMin-lo) < step*0.18 && (rawMin < 0 || !includeZero) {
		lo -= step
	}
	var ticks []float64
	for i := 0; i <= 16; i++ {
		val := lo + float64(i)*step
		if math.Abs(val) < step*1e-6 {
			val = 0
		}
		ticks = append(ticks, val)
		if val >= hi-step*1e-6 {
			break
		}
	}
	return lo, hi, ticks, step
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
	if span <= zeroEps {
		pad := math.Max(1, math.Abs(maxV)*0.25)
		return minV - pad, maxV + pad
	}
	return minV - span*0.08, maxV + span*0.14
}

func RenderPNG(req RenderRequest) (RenderResult, error) {
	if err := validateRequest(&req); err != nil {
		return RenderResult{}, err
	}
	sortRequestData(&req)
	pal := resolveTheme(req.Theme, req.AutoSignColor, req.ColorScheme)
	audit := buildVisualAudit(pal, req)

	showValues := true
	if req.ShowValues != nil {
		showValues = *req.ShowValues
	}
	showSummary := len(req.Series) == 1 && (req.ChartType == "bar" || req.ChartType == "horizontal_bar")
	if req.ShowSummary != nil {
		showSummary = *req.ShowSummary
	}

	regularBundle := loadFontBundle(req.FontPath)
	boldBundle := loadBoldFontBundle(regularBundle)
	fontSrc := regularBundle.sourceLabel
	if boldBundle.latinSource != "" && boldBundle.latinSource != regularBundle.latinSource {
		fontSrc = filepath.Base(boldBundle.latinSource) + "+" + regularBundle.sourceLabel
	}

	scale := math.Max(1.0, math.Min(1.75, float64(req.Width)/960.0))
	titleFace, closeTitle := makeFaceFromBundle(boldBundle, 24*scale)
	defer closeTitle()
	subFace, closeSub := makeFaceFromBundle(regularBundle, 13*scale)
	defer closeSub()
	summaryFace, closeSummary := makeFaceFromBundle(regularBundle, 12.2*scale)
	defer closeSummary()
	summaryBoldFace, closeSummaryBold := makeFaceFromBundle(boldBundle, 12.5*scale)
	defer closeSummaryBold()
	labelFace, closeLabel := makeFaceFromBundle(regularBundle, 12.8*scale)
	defer closeLabel()
	subLabelFace, closeSubLabel := makeFaceFromBundle(regularBundle, 10.5*scale)
	defer closeSubLabel()
	valFace, closeVal := makeFaceFromBundle(boldBundle, 12*scale)
	defer closeVal()
	tickFace, closeTick := makeFaceFromBundle(regularBundle, 11.2*scale)
	defer closeTick()
	footFace, closeFoot := makeFaceFromBundle(regularBundle, 10.8*scale)
	defer closeFoot()

	img := image.NewRGBA(image.Rect(0, 0, req.Width, req.Height))
	draw.Draw(img, img.Bounds(), &image.Uniform{pal.bg}, image.Point{}, draw.Src)

	outerPad := int(math.Round(20 * scale))
	cardX0, cardY0 := outerPad, outerPad
	cardX1, cardY1 := req.Width-outerPad, req.Height-outerPad
	cardR := float32(16 * scale)
	fillRoundedRectAA(img, float32(cardX0), float32(cardY0), float32(cardX1), float32(cardY1), cardR, pal.panel)
	drawTopAccentStrip(img, cardX0, cardY0, cardX1, int(math.Round(5*scale)), cardR, pal.accent)
	strokeRoundedRectAA(img, float32(cardX0), float32(cardY0), float32(cardX1), float32(cardY1), cardR, 1.2, pal.border)

	innerPad := int(math.Round(30 * scale))
	contentLeft := cardX0 + innerPad
	contentRight := cardX1 - innerPad

	// Right-aligned header legend
	legendW := measureHeaderLegend(pal, req, labelFace, scale)
	headerY := cardY0 + int(math.Round(38*scale))
	drawHeaderLegend(img, pal, req, labelFace, contentRight, headerY-int(math.Round(4*scale)), scale)

	titleMaxW := max(200, contentRight-contentLeft-legendW-int(math.Round(20*scale)))
	cursorY := headerY
	if title := strings.TrimSpace(req.Title); title != "" {
		drawTextLeft(img, titleFace, pal.text, contentLeft, cursorY, truncateToWidth(titleFace, title, titleMaxW))
		cursorY += int(math.Round(24 * scale))
	}
	if sub := strings.TrimSpace(req.Subtitle); sub != "" {
		drawTextLeft(img, subFace, pal.muted, contentLeft, cursorY, truncateToWidth(subFace, sub, contentRight-contentLeft))
		cursorY += int(math.Round(20 * scale))
	}

	// Optional summary KPI strip
	if showSummary {
		stripH := int(math.Round(36 * scale))
		stripY0 := cursorY + int(math.Round(4*scale))
		stripY1 := stripY0 + stripH
		fillRoundedRectAA(img, float32(contentLeft), float32(stripY0), float32(contentRight), float32(stripY1), float32(8*scale), pal.summaryBg)
		strokeRoundedRectAA(img, float32(contentLeft), float32(stripY0), float32(contentRight), float32(stripY1), float32(8*scale), 1.0, pal.border)
		baseY := stripY0 + stripH/2 + int(math.Round(4.5*scale))
		drawSummaryStrip(img, pal, req, audit, summaryFace, summaryBoldFace, contentLeft+int(math.Round(14*scale)), contentRight-int(math.Round(14*scale)), baseY, scale)
		cursorY = stripY1 + int(math.Round(14*scale))
	} else {
		cursorY += int(math.Round(10 * scale))
	}

	// Footer reserve with subtle divider line
	footerH := int(math.Round(34 * scale))
	hasFoot := strings.TrimSpace(req.Footnote) != "" || req.AutoSignColor
	if hasFoot {
		footerH = int(math.Round(42 * scale))
	}
	footerLineY := cardY1 - footerH
	if hasFoot {
		drawHLine(img, contentLeft, contentRight, footerLineY, pal.grid)
		footBaseY := footerLineY + int(math.Round(25*scale))
		schemeTag := ""
		if req.AutoSignColor {
			if req.ColorScheme == "us" {
				schemeTag = "US · 绿涨红跌"
			} else {
				schemeTag = "CN · 红涨绿跌"
			}
		}
		tagW := 0
		if schemeTag != "" {
			tagW = measureText(footFace, schemeTag)
			drawTextRight(img, footFace, pal.muted, contentRight, footBaseY, schemeTag)
		}
		if foot := strings.TrimSpace(req.Footnote); foot != "" {
			maxFootW := max(120, contentRight-contentLeft-tagW-int(math.Round(20*scale)))
			drawTextLeft(img, footFace, pal.muted, contentLeft, footBaseY, truncateToWidth(footFace, foot, maxFootW))
		}
	}

	plotTop := cursorY + int(math.Round(10*scale))
	plotBottom := footerLineY - int(math.Round(18*scale))

	rawMin, rawMax := computeValueBounds(req.Series, req.ChartType != "line")
	axisMin, axisMax, ticks, step := niceAxisRangeAndTicks(rawMin, rawMax, req.ChartType != "line", 5)

	switch req.ChartType {
	case "horizontal_bar":
		renderHorizontalBars(img, pal, req, contentLeft, plotTop, contentRight, plotBottom, axisMin, axisMax, ticks, step, showValues, scale, labelFace, subLabelFace, valFace, tickFace)
	case "line":
		renderLines(img, pal, req, contentLeft, plotTop, contentRight, plotBottom, axisMin, axisMax, ticks, step, showValues, scale, labelFace, subLabelFace, valFace, tickFace)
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
		FontSource:  fontSrc,
		VisualAudit: audit,
	}, nil
}

type legendItem struct {
	label string
	c     color.RGBA
}

func buildLegendItems(pal themePalette, req RenderRequest) []legendItem {
	if len(req.Series) == 1 && req.AutoSignColor && (req.ChartType == "bar" || req.ChartType == "horizontal_bar") {
		if req.ColorScheme == "us" {
			return []legendItem{
				{label: "上涨", c: pal.greenDown},
				{label: "下跌", c: pal.redUp},
				{label: "持平", c: pal.neutral},
			}
		}
		return []legendItem{
			{label: "上涨", c: pal.redUp},
			{label: "下跌", c: pal.greenDown},
			{label: "持平", c: pal.neutral},
		}
	}
	if len(req.Series) > 1 {
		items := make([]legendItem, 0, len(req.Series))
		for idx, s := range req.Series {
			c := parseHexColor(s.Color, parseHexColor(defaultSeriesPalette[idx%len(defaultSeriesPalette)], pal.text))
			name := strings.TrimSpace(s.Name)
			if name == "" {
				name = fmt.Sprintf("Series %d", idx+1)
			}
			items = append(items, legendItem{label: name, c: c})
		}
		return items
	}
	return nil
}

func measureHeaderLegend(pal themePalette, req RenderRequest, face font.Face, scale float64) int {
	items := buildLegendItems(pal, req)
	if len(items) == 0 {
		return 0
	}
	swatch := int(math.Round(10 * scale))
	gap := int(math.Round(16 * scale))
	total := 0
	for i, it := range items {
		total += swatch + int(math.Round(6*scale)) + measureText(face, it.label)
		if i < len(items)-1 {
			total += gap
		}
	}
	return total
}

func drawHeaderLegend(img *image.RGBA, pal themePalette, req RenderRequest, face font.Face, rightX, baseY int, scale float64) {
	items := buildLegendItems(pal, req)
	if len(items) == 0 {
		return
	}
	swatch := int(math.Round(10 * scale))
	gap := int(math.Round(16 * scale))
	x := rightX - measureHeaderLegend(pal, req, face, scale)
	for _, it := range items {
		fillRoundedRectAA(img, float32(x), float32(baseY-swatch+1), float32(x+swatch), float32(baseY+1), float32(2.5*scale), it.c)
		x += swatch + int(math.Round(6*scale))
		drawTextLeft(img, face, pal.subText, x, baseY+1, it.label)
		x += measureText(face, it.label) + gap
	}
}

type styledSpan struct {
	text string
	c    color.RGBA
	bold bool
}

func drawSummaryStrip(img *image.RGBA, pal themePalette, req RenderRequest, audit ChartVisualAudit, regFace, boldFace font.Face, leftX, rightX, baseY int, scale float64) {
	if custom := strings.TrimSpace(req.SummaryText); custom != "" {
		drawTextLeft(img, regFace, pal.subText, leftX, baseY, truncateToWidth(regFace, custom, max(100, rightX-leftX)))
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
	maxColor := pal.subText
	minColor := pal.subText
	avgColor := pal.text
	if req.AutoSignColor {
		maxColor = signColor(pal, req.ColorScheme, vals[maxIdx])
		minColor = signColor(pal, req.ColorScheme, vals[minIdx])
		avgColor = signColor(pal, req.ColorScheme, avg)
	}

	maxTitle := "最高: "
	minTitle := "最低: "
	if req.AutoSignColor {
		maxTitle = "领涨: "
		minTitle = "领跌: "
	}
	spans := []styledSpan{
		{text: maxTitle, c: pal.muted},
		{text: req.Categories[maxIdx] + " " + formatChartValue(vals[maxIdx], req.Unit), c: maxColor, bold: true},
		{text: "   |   ", c: pal.border},
		{text: minTitle, c: pal.muted},
		{text: req.Categories[minIdx] + " " + formatChartValue(vals[minIdx], req.Unit), c: minColor, bold: true},
		{text: "   |   ", c: pal.border},
		{text: "分布: ", c: pal.muted},
		{text: fmt.Sprintf("涨 %d / 平 %d / 跌 %d", audit.PositiveCount, audit.ZeroCount, audit.NegativeCount), c: pal.subText, bold: true},
		{text: "   |   ", c: pal.border},
		{text: "均值: ", c: pal.muted},
		{text: formatChartValue(avg, req.Unit), c: avgColor, bold: true},
	}
	maxW := rightX - leftX
	x := leftX
	for _, sp := range spans {
		f := regFace
		if sp.bold {
			f = boldFace
		}
		w := measureText(f, sp.text)
		if x+w > leftX+maxW {
			break
		}
		drawTextLeft(img, f, sp.c, x, baseY, sp.text)
		x += w
	}
	_ = scale
}

func renderVerticalBars(img *image.RGBA, pal themePalette, req RenderRequest, contentLeft, top, contentRight, bottom int, axisMin, axisMax float64, ticks []float64, step float64, showValues bool, scale float64, labelFace, subLabelFace, valFace, tickFace font.Face) {
	maxTickW := 0
	for _, tv := range ticks {
		if w := measureText(tickFace, formatAxisTick(tv, step, req.Unit)); w > maxTickW {
			maxTickW = w
		}
	}
	left := contentLeft + maxTickW + int(math.Round(14*scale))
	right := contentRight - int(math.Round(8*scale))

	hasSub := len(req.SubLabels) == len(req.Categories)
	labelReserve := int(math.Round(30 * scale))
	if hasSub {
		labelReserve += int(math.Round(16 * scale))
	}
	plotTop := top
	plotBottom := bottom - labelReserve
	if showValues {
		// Reserve vertical space so bar labels above positive / below negative bars never collide with edges.
		plotTop += int(math.Round(14 * scale))
		if axisMin < 0 {
			plotBottom -= int(math.Round(14 * scale))
		}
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
		drawDashedHLine(img, left, right, y, int(math.Round(6*scale)), int(math.Round(5*scale)), pal.grid)
		drawTextRight(img, tickFace, pal.muted, left-int(math.Round(10*scale)), y+int(math.Round(4*scale)), formatAxisTick(tv, step, req.Unit))
	}

	zeroY := yFor(0)
	if zeroY < plotTop {
		zeroY = plotTop
	}
	if zeroY > plotBottom {
		zeroY = plotBottom
	}
	if axisMin <= 0 && axisMax >= 0 {
		drawTextRight(img, tickFace, pal.subText, left-int(math.Round(10*scale)), zeroY+int(math.Round(4*scale)), formatAxisTick(0, step, req.Unit))
	}
	drawRect(img, left, zeroY-1, right, zeroY+1, pal.zeroAxis)

	nCat := len(req.Categories)
	nSer := len(req.Series)
	groupW := float64(plotW) / float64(nCat)
	innerW := groupW * 0.64
	barW := innerW / float64(nSer)
	minBarW := 6.0 * scale
	maxBarW := 72.0 * scale
	if barW < minBarW {
		barW = minBarW
	}
	if barW > maxBarW {
		barW = maxBarW
	}
	gap := 2.0 * scale
	if nSer == 1 {
		gap = 0
	}
	totalGroupBarsW := barW*float64(nSer) + gap*float64(max(0, nSer-1))
	barR := float32(math.Min(6.0*scale, barW/3.0))

	// Determine whether category labels need staggering to stay legible
	maxCatW := 0
	for _, cat := range req.Categories {
		if w := measureText(labelFace, cat); w > maxCatW {
			maxCatW = w
		}
	}
	stagger := nCat > 6 && float64(maxCatW) > groupW*0.92 && !hasSub

	for ci, cat := range req.Categories {
		groupCenter := float64(left) + groupW*(float64(ci)+0.5)
		startX := groupCenter - totalGroupBarsW/2
		for si := 0; si < nSer; si++ {
			val := req.Series[si].Values[ci]
			bx0 := float32(startX + float64(si)*(barW+gap))
			bx1 := float32(bx0) + float32(barW)
			valY := yFor(val)
			c := resolveBarColor(pal, req, si, ci, val)
			isZero := req.AutoSignColor && math.Abs(val) <= zeroEps
			if isZero {
				halfTick := int(math.Round(1.5 * scale))
				fillRoundedRectAA(img, bx0, float32(zeroY-halfTick), bx1, float32(zeroY+halfTick), float32(1.5*scale), pal.neutral)
			} else if val > 0 {
				if zeroY-valY < 3 {
					valY = zeroY - 3
				}
				fillBarRoundedAA(img, bx0, float32(valY), bx1, float32(zeroY-1), barR, true, false, c)
			} else {
				if valY-zeroY < 3 {
					valY = zeroY + 3
				}
				fillBarRoundedAA(img, bx0, float32(zeroY+1), bx1, float32(valY), barR, false, true, c)
			}
			if showValues {
				lbl := formatChartValue(val, req.Unit)
				cx := int(math.Round(float64(bx0+bx1) / 2))
				lblColor := pal.text
				if isZero {
					lblColor = pal.muted
				}
				if val >= 0 || isZero {
					drawTextCenter(img, valFace, lblColor, cx, valY-int(math.Round(8*scale)), lbl)
				} else {
					drawTextCenter(img, valFace, lblColor, cx, valY+int(math.Round(15*scale)), lbl)
				}
			}
		}
		catY := bottom - labelReserve + int(math.Round(22*scale))
		if stagger && ci%2 == 1 {
			catY += int(math.Round(14 * scale))
		}
		maxLabelW := int(math.Round(groupW * 1.15))
		if stagger {
			maxLabelW = int(math.Round(groupW * 1.8))
		}
		drawTextCenter(img, labelFace, pal.subText, int(math.Round(groupCenter)), catY, truncateToWidth(labelFace, cat, max(40, maxLabelW)))
		if hasSub && strings.TrimSpace(req.SubLabels[ci]) != "" {
			drawTextCenter(img, subLabelFace, pal.muted, int(math.Round(groupCenter)), catY+int(math.Round(16*scale)), truncateToWidth(subLabelFace, req.SubLabels[ci], max(40, maxLabelW)))
		}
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
	maxValW := 0
	if showValues {
		for _, s := range req.Series {
			for _, v := range s.Values {
				if w := measureText(valFace, formatChartValue(v, req.Unit)); w > maxValW {
					maxValW = w
				}
			}
		}
	}

	left := min(contentLeft+int(float64(contentRight-contentLeft)*0.40), contentLeft+max(int(math.Round(80*scale)), maxCatW+int(math.Round(18*scale))))
	rightPad := int(math.Round(24 * scale))
	if showValues {
		rightPad = maxValW + int(math.Round(22*scale))
	}
	leftPlotPad := 0
	if showValues && axisMin < 0 {
		leftPlotPad = maxValW + int(math.Round(16*scale))
	}
	right := contentRight - rightPad
	plotLeft := left + leftPlotPad
	if right-plotLeft < 160 {
		plotLeft = left
		right = contentRight - int(math.Round(16*scale))
	}
	plotTop := top
	plotBottom := bottom - int(math.Round(26*scale))
	plotW := max(1, right-plotLeft)
	plotH := max(1, plotBottom-plotTop)

	xFor := func(v float64) int {
		return plotLeft + int(math.Round(((v-axisMin)/(axisMax-axisMin))*float64(plotW)))
	}

	nCat := len(req.Categories)
	nSer := len(req.Series)
	rowH := float64(plotH) / float64(nCat)

	// Alternating row bands across label + plot for effortless horizontal scanning
	for ci := 0; ci < nCat; ci++ {
		if ci%2 == 0 {
			ry0 := plotTop + int(math.Round(float64(ci)*rowH))
			ry1 := plotTop + int(math.Round(float64(ci+1)*rowH))
			fillRoundedRectAA(img, float32(contentLeft), float32(ry0+1), float32(contentRight), float32(ry1-1), float32(6*scale), pal.rowAlt)
		}
	}

	for _, tv := range ticks {
		x := xFor(tv)
		if math.Abs(tv) <= zeroEps {
			continue
		}
		drawDashedVLine(img, x, plotTop, plotBottom, int(math.Round(6*scale)), int(math.Round(5*scale)), pal.grid)
		drawTextCenter(img, tickFace, pal.muted, x, plotBottom+int(math.Round(18*scale)), formatAxisTick(tv, step, req.Unit))
	}
	zeroX := xFor(0)
	if zeroX < plotLeft {
		zeroX = plotLeft
	}
	if zeroX > right {
		zeroX = right
	}
	if axisMin <= 0 && axisMax >= 0 {
		drawTextCenter(img, tickFace, pal.subText, zeroX, plotBottom+int(math.Round(18*scale)), formatAxisTick(0, step, req.Unit))
	}
	drawRect(img, zeroX-1, plotTop, zeroX+1, plotBottom, pal.zeroAxis)

	barH := (rowH * 0.62) / float64(nSer)
	minBarH := 8.0 * scale
	maxBarH := 34.0 * scale
	if barH < minBarH {
		barH = minBarH
	}
	if barH > maxBarH {
		barH = maxBarH
	}
	gap := 2.0 * scale
	if nSer == 1 {
		gap = 0
	}
	totalH := barH*float64(nSer) + gap*float64(max(0, nSer-1))
	barR := float32(math.Min(6.0*scale, barH/3.0))
	labelMaxW := max(50, left-contentLeft-int(math.Round(18*scale)))

	for ci, cat := range req.Categories {
		rowCenter := float64(plotTop) + rowH*(float64(ci)+0.5)
		if hasSub && strings.TrimSpace(req.SubLabels[ci]) != "" {
			drawTextRight(img, labelFace, pal.text, left-int(math.Round(14*scale)), int(math.Round(rowCenter))-int(math.Round(2*scale)), truncateToWidth(labelFace, cat, labelMaxW))
			drawTextRight(img, subLabelFace, pal.muted, left-int(math.Round(14*scale)), int(math.Round(rowCenter))+int(math.Round(13*scale)), truncateToWidth(subLabelFace, req.SubLabels[ci], labelMaxW))
		} else {
			drawTextRight(img, labelFace, pal.text, left-int(math.Round(14*scale)), int(math.Round(rowCenter))+int(math.Round(4*scale)), truncateToWidth(labelFace, cat, labelMaxW))
		}
		startY := rowCenter - totalH/2
		for si := 0; si < nSer; si++ {
			val := req.Series[si].Values[ci]
			by0 := float32(startY + float64(si)*(barH+gap))
			by1 := by0 + float32(barH)
			valX := xFor(val)
			c := resolveBarColor(pal, req, si, ci, val)
			isZero := req.AutoSignColor && math.Abs(val) <= zeroEps
			if isZero {
				halfTick := int(math.Round(1.5 * scale))
				fillRoundedRectAA(img, float32(zeroX-halfTick), by0, float32(zeroX+halfTick), by1, float32(1.5*scale), pal.neutral)
			} else if val > 0 {
				if valX-zeroX < 3 {
					valX = zeroX + 3
				}
				fillHBarRoundedAA(img, float32(zeroX+1), by0, float32(valX), by1, barR, false, true, c)
			} else {
				if zeroX-valX < 3 {
					valX = zeroX - 3
				}
				fillHBarRoundedAA(img, float32(valX), by0, float32(zeroX-1), by1, barR, true, false, c)
			}
			if showValues {
				lbl := formatChartValue(val, req.Unit)
				cy := int(math.Round(float64(by0+by1)/2)) + int(math.Round(4.5*scale))
				lblColor := pal.text
				if isZero {
					lblColor = pal.muted
				}
				if val >= 0 || isZero {
					drawTextLeft(img, valFace, lblColor, valX+int(math.Round(8*scale)), cy, lbl)
				} else {
					drawTextRight(img, valFace, lblColor, valX-int(math.Round(8*scale)), cy, lbl)
				}
			}
		}
	}
}

func renderLines(img *image.RGBA, pal themePalette, req RenderRequest, contentLeft, top, contentRight, bottom int, axisMin, axisMax float64, ticks []float64, step float64, showValues bool, scale float64, labelFace, subLabelFace, valFace, tickFace font.Face) {
	maxTickW := 0
	for _, tv := range ticks {
		if w := measureText(tickFace, formatAxisTick(tv, step, req.Unit)); w > maxTickW {
			maxTickW = w
		}
	}
	left := contentLeft + maxTickW + int(math.Round(14*scale))
	right := contentRight - int(math.Round(18*scale))
	hasSub := len(req.SubLabels) == len(req.Categories)
	labelReserve := int(math.Round(30 * scale))
	if hasSub {
		labelReserve += int(math.Round(16 * scale))
	}
	plotTop := top + int(math.Round(10*scale))
	plotBottom := bottom - labelReserve
	plotW := max(1, right-left)
	plotH := max(1, plotBottom-plotTop)

	yFor := func(v float64) int {
		return plotBottom - int(math.Round(((v-axisMin)/(axisMax-axisMin))*float64(plotH)))
	}

	for _, tv := range ticks {
		y := yFor(tv)
		drawDashedHLine(img, left, right, y, int(math.Round(6*scale)), int(math.Round(5*scale)), pal.grid)
		drawTextRight(img, tickFace, pal.muted, left-int(math.Round(10*scale)), y+int(math.Round(4*scale)), formatAxisTick(tv, step, req.Unit))
	}
	drawRect(img, left, plotBottom-1, right, plotBottom+1, pal.zeroAxis)

	nCat := len(req.Categories)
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
			drawTextCenter(img, labelFace, pal.subText, cx, plotBottom+int(math.Round(22*scale)), cat)
			if hasSub && strings.TrimSpace(req.SubLabels[ci]) != "" {
				drawTextCenter(img, subLabelFace, pal.muted, cx, plotBottom+int(math.Round(38*scale)), req.SubLabels[ci])
			}
		}
	}

	strokeW := float32(3.5 * scale)
	if strokeW > 5.0 {
		strokeW = 5.0
	}
	outerR := float32(5.5 * scale)
	innerR := float32(3.2 * scale)

	for si, s := range req.Series {
		c := parseHexColor(s.Color, parseHexColor(defaultSeriesPalette[si%len(defaultSeriesPalette)], pal.redUp))
		if nCat > 1 && si == 0 {
			alpha := uint8(30)
			if len(req.Series) > 1 {
				alpha = 18
			}
			fillColor := color.NRGBA{R: c.R, G: c.G, B: c.B, A: alpha}
			pts := make([]image.Point, nCat)
			for ci, val := range s.Values {
				pts[ci] = image.Pt(xFor(ci), yFor(val))
			}
			fillAreaUnderLine(img, pts, plotBottom, fillColor)
		}
		for ci := 0; ci < nCat-1; ci++ {
			drawThickLine(img, float32(xFor(ci)), float32(yFor(s.Values[ci])), float32(xFor(ci+1)), float32(yFor(s.Values[ci+1])), strokeW, c)
		}
		for ci, val := range s.Values {
			px, py := xFor(ci), yFor(val)
			fillCircleAA(img, float32(px), float32(py), outerR, pal.panel)
			fillCircleAA(img, float32(px), float32(py), innerR, c)
			if showValues && (nCat <= 12 || ci == 0 || ci == nCat-1 || ci%xStep == 0) {
				dy := -int(math.Round(11 * scale))
				if si%2 == 1 {
					dy = int(math.Round(19 * scale))
				}
				drawTextCenter(img, valFace, pal.text, px, py+dy, formatChartValue(val, req.Unit))
			}
		}
	}
}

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

func roundedRectPath(rast *vector.Rasterizer, x0, y0, x1, y1, rTL, rTR, rBR, rBL float32) {
	w := x1 - x0
	h := y1 - y0
	maxR := float32(math.Min(float64(w), float64(h)) / 2)
	clampR := func(r float32) float32 {
		if r < 0 {
			return 0
		}
		if r > maxR {
			return maxR
		}
		return r
	}
	rTL, rTR, rBR, rBL = clampR(rTL), clampR(rTR), clampR(rBR), clampR(rBL)
	const k = float32(0.55228475)
	rast.MoveTo(x0+rTL, y0)
	rast.LineTo(x1-rTR, y0)
	if rTR > 0 {
		rast.CubeTo(x1-rTR*(1-k), y0, x1, y0+rTR*(1-k), x1, y0+rTR)
	}
	rast.LineTo(x1, y1-rBR)
	if rBR > 0 {
		rast.CubeTo(x1, y1-rBR*(1-k), x1-rBR*(1-k), y1, x1-rBR, y1)
	}
	rast.LineTo(x0+rBL, y1)
	if rBL > 0 {
		rast.CubeTo(x0+rBL*(1-k), y1, x0, y1-rBL*(1-k), x0, y1-rBL)
	}
	rast.LineTo(x0, y0+rTL)
	if rTL > 0 {
		rast.CubeTo(x0, y0+rTL*(1-k), x0+rTL*(1-k), y0, x0+rTL, y0)
	}
	rast.ClosePath()
}

func fillRoundedRectAA(img *image.RGBA, x0, y0, x1, y1, r float32, c color.RGBA) {
	if x1 <= x0 || y1 <= y0 {
		return
	}
	rast := vector.NewRasterizer(img.Bounds().Dx(), img.Bounds().Dy())
	roundedRectPath(rast, x0, y0, x1, y1, r, r, r, r)
	rast.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{})
}

func strokeRoundedRectAA(img *image.RGBA, x0, y0, x1, y1, r, width float32, c color.RGBA) {
	if x1 <= x0 || y1 <= y0 || width <= 0 {
		return
	}
	rast := vector.NewRasterizer(img.Bounds().Dx(), img.Bounds().Dy())
	roundedRectPath(rast, x0, y0, x1, y1, r, r, r, r)
	// Inner cutout (counter-clockwise via EvenOdd? vector.Rasterizer uses nonzero; draw outer+inner difference into alpha mask)
	inner := vector.NewRasterizer(img.Bounds().Dx(), img.Bounds().Dy())
	ir := r - width
	if ir < 0 {
		ir = 0
	}
	roundedRectPath(inner, x0+width, y0+width, x1-width, y1-width, ir, ir, ir, ir)
	b := img.Bounds()
	outerMask := image.NewAlpha(b)
	innerMask := image.NewAlpha(b)
	rast.Draw(outerMask, b, image.Opaque, image.Point{})
	inner.Draw(innerMask, b, image.Opaque, image.Point{})
	for y := max(b.Min.Y, int(math.Floor(float64(y0-1)))); y < min(b.Max.Y, int(math.Ceil(float64(y1+1)))); y++ {
		for x := max(b.Min.X, int(math.Floor(float64(x0-1)))); x < min(b.Max.X, int(math.Ceil(float64(x1+1)))); x++ {
			oa := int(outerMask.AlphaAt(x, y).A)
			ia := int(innerMask.AlphaAt(x, y).A)
			da := oa - ia
			if da <= 0 {
				continue
			}
			blendPixel(img, x, y, c, uint8(da))
		}
	}
}

func drawTopAccentStrip(img *image.RGBA, x0, y0, x1, height int, cardR float32, c color.RGBA) {
	if height <= 0 {
		return
	}
	b := img.Bounds()
	cardMask := image.NewAlpha(b)
	rast := vector.NewRasterizer(b.Dx(), b.Dy())
	roundedRectPath(rast, float32(x0), float32(y0), float32(x1), float32(y0+int(cardR)*2+height), cardR, cardR, cardR, cardR)
	rast.Draw(cardMask, b, image.Opaque, image.Point{})
	for y := max(b.Min.Y, y0); y < min(b.Max.Y, y0+height); y++ {
		for x := max(b.Min.X, x0); x < min(b.Max.X, x1); x++ {
			a := cardMask.AlphaAt(x, y).A
			if a > 0 {
				blendPixel(img, x, y, c, a)
			}
		}
	}
}

func fillBarRoundedAA(img *image.RGBA, x0, y0, x1, y1, r float32, roundTop, roundBottom bool, c color.RGBA) {
	if x1 <= x0 || y1 <= y0 {
		return
	}
	var rTL, rTR, rBR, rBL float32
	if roundTop {
		rTL, rTR = r, r
	}
	if roundBottom {
		rBR, rBL = r, r
	}
	rast := vector.NewRasterizer(img.Bounds().Dx(), img.Bounds().Dy())
	roundedRectPath(rast, x0, y0, x1, y1, rTL, rTR, rBR, rBL)
	rast.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{})
}

func fillHBarRoundedAA(img *image.RGBA, x0, y0, x1, y1, r float32, roundLeft, roundRight bool, c color.RGBA) {
	if x1 <= x0 || y1 <= y0 {
		return
	}
	var rTL, rTR, rBR, rBL float32
	if roundLeft {
		rTL, rBL = r, r
	}
	if roundRight {
		rTR, rBR = r, r
	}
	rast := vector.NewRasterizer(img.Bounds().Dx(), img.Bounds().Dy())
	roundedRectPath(rast, x0, y0, x1, y1, rTL, rTR, rBR, rBL)
	rast.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{})
}

func fillCircleAA(img *image.RGBA, cx, cy, r float32, c color.RGBA) {
	if r <= 0 {
		return
	}
	rast := vector.NewRasterizer(img.Bounds().Dx(), img.Bounds().Dy())
	roundedRectPath(rast, cx-r, cy-r, cx+r, cy+r, r, r, r, r)
	rast.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{})
}

func fillAreaUnderLine(img *image.RGBA, pts []image.Point, baseY int, c color.NRGBA) {
	if len(pts) < 2 {
		return
	}
	rast := vector.NewRasterizer(img.Bounds().Dx(), img.Bounds().Dy())
	rast.MoveTo(float32(pts[0].X), float32(baseY))
	for _, p := range pts {
		rast.LineTo(float32(p.X), float32(p.Y))
	}
	rast.LineTo(float32(pts[len(pts)-1].X), float32(baseY))
	rast.ClosePath()
	rast.Draw(img, img.Bounds(), &image.Uniform{c}, image.Point{})
}

func blendPixel(img *image.RGBA, x, y int, c color.RGBA, coverage uint8) {
	dst := img.RGBAAt(x, y)
	alpha := (float64(c.A) / 255.0) * (float64(coverage) / 255.0)
	inv := 1.0 - alpha
	img.SetRGBA(x, y, color.RGBA{
		R: uint8(math.Round(float64(c.R)*alpha + float64(dst.R)*inv)),
		G: uint8(math.Round(float64(c.G)*alpha + float64(dst.G)*inv)),
		B: uint8(math.Round(float64(c.B)*alpha + float64(dst.B)*inv)),
		A: 255,
	})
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
