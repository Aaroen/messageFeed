package chart

import (
	"image"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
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
