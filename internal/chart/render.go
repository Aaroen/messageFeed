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
	DefaultWidth  = 1280
	DefaultHeight = 720
	MinWidth      = 640
	MaxWidth      = 2000
	MinHeight     = 400
	MaxHeight     = 1800
	MaxCategories = 30
	MaxSeries     = 6
	zeroEps       = 1e-9
)

var defaultRegularCandidateFontPaths = []string{
	"/opt/messagefeed/assets/fonts/NotoSansSC-Regular.otf",
	"/opt/messagefeed/assets/fonts/cjk.ttf",
	"/usr/share/fonts/truetype/noto/NotoSansSC-Regular.ttf",
	"/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf",
}

var defaultMediumCandidateFontPaths = []string{
	"/opt/messagefeed/assets/fonts/NotoSansSC-Medium.otf",
}

var defaultBoldCandidateFontPaths = []string{
	"/opt/messagefeed/assets/fonts/NotoSansSC-Bold.otf",
	"/opt/messagefeed/assets/fonts/cjk-bold.ttf",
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

var lightSeriesPalette = []string{
	"#1F5A8A", // editorial slate blue
	"#C83E37", // muted vermilion
	"#1B835A", // deep pine green
	"#C2781F", // ochre amber
	"#6D4C9E", // dusty plum
	"#5A6772", // cool graphite
}

var darkSeriesPalette = []string{
	"#5B9BD5", // muted sky steel
	"#D94E45", // restrained crimson
	"#26A170", // calm terminal green
	"#D99B43", // warm brass
	"#9C7FD1", // soft iris
	"#9CA3AF", // neutral silver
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
	Theme         string   `json:"theme,omitempty"` // "light" (default) or "dark"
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
	bg            color.RGBA
	ink           color.RGBA
	subInk        color.RGBA
	muted         color.RGBA
	faint         color.RGBA
	rule          color.RGBA
	topMark       color.RGBA
	grid          color.RGBA
	zeroAxis      color.RGBA
	redUp         color.RGBA
	greenDown     color.RGBA
	neutral       color.RGBA
	seriesPalette []string
	isDark        bool
}

// resolveTheme defaults to Editorial Paper (light) unless "dark" is explicitly requested.
func resolveTheme(theme string) themePalette {
	if strings.EqualFold(strings.TrimSpace(theme), "dark") {
		return themePalette{
			bg:            color.RGBA{17, 17, 19, 255},    // #111113
			ink:           color.RGBA{242, 242, 242, 255}, // #F2F2F2
			subInk:        color.RGBA{212, 212, 216, 255}, // #D4D4D8
			muted:         color.RGBA{142, 142, 147, 255}, // #8E8E93
			faint:         color.RGBA{99, 99, 102, 255},   // #636366
			rule:          color.RGBA{36, 36, 39, 255},    // #242427
			topMark:       color.RGBA{242, 242, 242, 255}, // #F2F2F2
			grid:          color.RGBA{32, 32, 35, 255},    // #202023
			zeroAxis:      color.RGBA{142, 142, 147, 255}, // #8E8E93
			redUp:         color.RGBA{217, 78, 69, 255},   // #D94E45
			greenDown:     color.RGBA{38, 161, 112, 255},  // #26A170
			neutral:       color.RGBA{99, 99, 102, 255},   // #636366
			seriesPalette: darkSeriesPalette,
			isDark:        true,
		}
	}
	return themePalette{
		bg:            color.RGBA{250, 250, 248, 255}, // #FAFAF8
		ink:           color.RGBA{20, 20, 20, 255},    // #141414
		subInk:        color.RGBA{46, 46, 50, 255},    // #2E2E32
		muted:         color.RGBA{107, 114, 128, 255}, // #6B7280
		faint:         color.RGBA{156, 163, 175, 255}, // #9CA3AF
		rule:          color.RGBA{229, 227, 220, 255}, // #E5E3DC
		topMark:       color.RGBA{20, 20, 20, 255},    // #141414
		grid:          color.RGBA{234, 232, 225, 255}, // #EAE8E1
		zeroAxis:      color.RGBA{46, 46, 50, 255},    // #2E2E32
		redUp:         color.RGBA{200, 62, 55, 255},   // #C83E37
		greenDown:     color.RGBA{27, 131, 90, 255},   // #1B835A
		neutral:       color.RGBA{148, 163, 184, 255}, // #94A3B8
		seriesPalette: lightSeriesPalette,
		isDark:        false,
	}
}

type cachedFont struct {
	font   *opentype.Font
	file   *os.File // kept open for ParseReaderAt-backed fonts to avoid heap bloat
	source string
}

type fontBundle struct {
	latin       *opentype.Font
	latinSource string
	cjk         *opentype.Font
	cjkSource   string
	sourceLabel string
}

type fontSet struct {
	regular fontBundle
	medium  fontBundle
	bold    fontBundle
	label   string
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
		path = strings.TrimSpace(path)
		if path == "" {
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
		f, err := os.Open(path)
		if err != nil {
			fontCacheMu.Lock()
			fontCache[path] = cachedFont{}
			fontCacheMu.Unlock()
			continue
		}
		lower := strings.ToLower(path)
		var parsed *opentype.Font
		if strings.HasSuffix(lower, ".ttc") || strings.HasSuffix(lower, ".otc") {
			col, cErr := opentype.ParseCollectionReaderAt(f)
			if cErr == nil && col.NumFonts() > 0 {
				parsed, err = col.Font(0)
			} else {
				err = cErr
			}
		} else {
			parsed, err = opentype.ParseReaderAt(f)
		}
		if err != nil || parsed == nil {
			_ = f.Close()
			fontCacheMu.Lock()
			fontCache[path] = cachedFont{}
			fontCacheMu.Unlock()
			continue
		}
		fontCacheMu.Lock()
		fontCache[path] = cachedFont{font: parsed, file: f, source: path}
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
	cjkCandidates := make([]string, 0, len(defaultRegularCandidateFontPaths)+1)
	if trimmed := strings.TrimSpace(explicitPath); trimmed != "" {
		cjkCandidates = append(cjkCandidates, trimmed)
	}
	cjkCandidates = append(cjkCandidates, defaultRegularCandidateFontPaths...)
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

func loadFontSet(explicitPath string) fontSet {
	regular := loadFontBundle(explicitPath)
	unifiedCJK := regular.latin != nil && regular.latin == regular.cjk

	medium := regular
	if mf, mSrc := loadFirstValidFont(defaultMediumCandidateFontPaths); mf != nil && fontHasRune(mf, '0') && fontHasRune(mf, '中') {
		medium = fontBundle{
			latin:       mf,
			latinSource: mSrc,
			cjk:         mf,
			cjkSource:   mSrc,
			sourceLabel: filepath.Base(mSrc),
		}
	}

	bold := regular
	if bf, bSrc := loadFirstValidFont(defaultBoldCandidateFontPaths); bf != nil && fontHasRune(bf, '0') && fontHasRune(bf, '中') {
		bold = fontBundle{
			latin:       bf,
			latinSource: bSrc,
			cjk:         bf,
			cjkSource:   bSrc,
			sourceLabel: filepath.Base(bSrc),
		}
	} else if !unifiedCJK {
		// Only fall back to DejaVu Bold when no unified CJK+Latin font is available,
		// preventing mismatched heavy Latin glyphs next to light CJK fallback glyphs.
		if bl, blSrc := loadFirstValidFont(defaultBoldLatinCandidateFontPaths); bl != nil {
			bold = fontBundle{
				latin:       bl,
				latinSource: blSrc,
				cjk:         regular.cjk,
				cjkSource:   regular.cjkSource,
				sourceLabel: filepath.Base(blSrc),
			}
			if regular.cjkSource != "" {
				bold.sourceLabel += "+" + filepath.Base(regular.cjkSource)
			}
		}
	}

	parts := []string{regular.sourceLabel}
	if medium.sourceLabel != regular.sourceLabel {
		parts = append(parts, medium.sourceLabel)
	}
	if bold.sourceLabel != regular.sourceLabel && bold.sourceLabel != medium.sourceLabel {
		parts = append(parts, bold.sourceLabel)
	}
	return fontSet{
		regular: regular,
		medium:  medium,
		bold:    bold,
		label:   strings.Join(parts, "+"),
	}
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
	opts := &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone}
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
	if c.R >= 165 && c.G < 115 && c.B < 115 {
		return "red"
	}
	if c.G >= 120 && c.R < 95 && c.B < 135 {
		return "green"
	}
	if math.Abs(float64(c.R)-float64(c.G)) <= 24 && math.Abs(float64(c.G)-float64(c.B)) <= 28 {
		return "neutral_gray"
	}
	if c.B >= 130 && c.R < 100 {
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
			if len(req.SubLabels) > 0 {
				req.Height = max(560, min(1500, 240+len(req.Categories)*72))
			} else {
				req.Height = max(520, min(1400, 220+len(req.Categories)*56))
			}
		} else {
			req.Height = DefaultHeight
		}
	}
	req.Width = max(MinWidth, min(MaxWidth, req.Width))
	req.Height = max(MinHeight, min(MaxHeight, req.Height))
	req.ColorScheme = strings.ToLower(strings.TrimSpace(req.ColorScheme))
	if req.ColorScheme == "" || (req.ColorScheme != "cn" && req.ColorScheme != "us") {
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
	fallback := parseHexColor(pal.seriesPalette[seriesIdx%len(pal.seriesPalette)], pal.ink)
	return parseHexColor(s.Color, fallback)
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

func computeRawValueRange(series []Series, includeZero bool) (float64, float64) {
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
	return minV, maxV
}

// niceAxisRangeAndTicks picks compact editorial ticks without forcing extra empty outer bands.
// Pixel-space margins handle direct value labels so bars never look drowned in dead space.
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
		base := math.Max(1, math.Abs(rawMax)*0.2)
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
		if cand >= rough*0.85 && count >= 3 && count <= 7 {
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

	rawMin, rawMax := computeRawValueRange(req.Series, req.ChartType != "line")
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
	// Line charts with <= 4 series use direct right-end labels instead of a separate legend.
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
	plotLeft := contentLeft + catColW + leftPlotPad
	right := contentRight - rightPad
	if right-plotLeft < 200 {
		plotLeft = contentLeft + catColW + int(math.Round(18*scale))
		right = contentRight - int(math.Round(12*scale))
	}
	plotTop := top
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
		// Subtle horizontal baseline separator only on dense tables? Keep pure whitespace per FT/Datawrapper!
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
			if showValues {
				lbl := formatChartValue(val, req.Unit)
				cy := (by0+by1)/2 + int(math.Round(4.5*scale))
				lblColor := pal.ink
				if isZero {
					lblColor = pal.muted
				}
				if val >= 0 || isZero {
					drawTextLeft(img, valFace, lblColor, valX+int(math.Round(9*scale)), cy, lbl)
				} else {
					drawTextRight(img, valFace, lblColor, valX-int(math.Round(9*scale)), cy, lbl)
				}
			}
		}
	}
}

type lineEndLabel struct {
	seriesIdx int
	name      string
	valText   string
	color     color.RGBA
	y         float64
}

func resolveEndLabelCollisions(labels []lineEndLabel, minY, maxY, minGap float64) {
	if len(labels) <= 1 {
		return
	}
	sort.SliceStable(labels, func(i, j int) bool {
		return labels[i].y < labels[j].y
	})
	// Forward push down
	for i := 1; i < len(labels); i++ {
		if labels[i].y-labels[i-1].y < minGap {
			labels[i].y = labels[i-1].y + minGap
		}
	}
	// Pull up if overflowing bottom
	if overflow := labels[len(labels)-1].y - maxY; overflow > 0 {
		labels[len(labels)-1].y -= overflow
		for i := len(labels) - 2; i >= 0; i-- {
			if labels[i+1].y-labels[i].y < minGap {
				labels[i].y = labels[i+1].y - minGap
			}
		}
	}
	// Clamp top if needed
	if labels[0].y < minY {
		labels[0].y = minY
		for i := 1; i < len(labels); i++ {
			if labels[i].y-labels[i-1].y < minGap {
				labels[i].y = labels[i-1].y + minGap
			}
		}
	}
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
			// Omit final inline value when direct end-label already shows it
			if drawInlineVals && !(useDirectEndLabels && ci == nCat-1) {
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
