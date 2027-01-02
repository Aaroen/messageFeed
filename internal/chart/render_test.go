package chart

import (
	"bytes"
	"image/png"
	"math"
	"strings"
	"testing"

	"golang.org/x/image/font/basicfont"
)

func TestRenderPNGBarHorizontalAndLine(t *testing.T) {
	for _, tc := range []struct {
		name  string
		req   RenderRequest
		wantW int
		wantH int
	}{
		{
			name: "vertical_bar_auto_sign_cn_zero",
			req: RenderRequest{
				ChartType:     "bar",
				Title:         "A-Share Sectors",
				Subtitle:      "Test zero bar label",
				Footnote:      "Source: test",
				Unit:          "%",
				AutoSignColor: true,
				ColorScheme:   "cn",
				Categories:    []string{"Semi", "Bank", "Med", "Tech"},
				SubLabels:     []string{"512480", "512800", "512010", "515000"},
				Series:        []Series{{Name: "Change", Values: []float64{2.35, -1.12, 0.0, 0.85}}},
			},
			wantW: DefaultWidth,
			wantH: DefaultHeight,
		},
		{
			name: "horizontal_bar_auto_height_min",
			req: RenderRequest{
				ChartType:     "horizontal_bar",
				Title:         "US Sectors",
				Theme:         "light",
				Unit:          "%",
				AutoSignColor: true,
				ColorScheme:   "us",
				Categories:    []string{"Energy", "Finance", "Semi"},
				Series:        []Series{{Name: "Chg", Values: []float64{1.05, 0.44, -0.67}}},
			},
			wantW: DefaultWidth,
			wantH: 720,
		},
		{
			name: "horizontal_bar_auto_height_scaled",
			req: RenderRequest{
				ChartType:     "horizontal_bar",
				Title:         "12 Sectors",
				Unit:          "%",
				AutoSignColor: true,
				ColorScheme:   "cn",
				Categories:    []string{"S1", "S2", "S3", "S4", "S5", "S6", "S7", "S8", "S9", "S10", "S11", "S12"},
				Series:        []Series{{Name: "Chg", Values: []float64{3.1, 2.5, 1.9, 1.2, 0.8, 0.2, 0, -0.3, -0.7, -1.1, -1.5, -2.2}}},
			},
			wantW: DefaultWidth,
			wantH: 320 + 12*64,
		},
		{
			name: "line_multi_series",
			req: RenderRequest{
				ChartType:  "line",
				Title:      "Index Trend",
				Categories: []string{"12-23", "12-24", "12-25", "12-28", "12-29"},
				Series: []Series{
					{Name: "CSI300", Values: []float64{3929, 3930, 3902, 3900, 3945}, Color: "#EF4444"},
					{Name: "HSTECH", Values: []float64{3592, 3621, 3600, 3495, 3550}, Color: "#3B82F6"},
				},
			},
			wantW: DefaultWidth,
			wantH: DefaultHeight,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := RenderPNG(tc.req)
			if err != nil {
				t.Fatalf("RenderPNG: %v", err)
			}
			if res.Width != tc.wantW || res.Height != tc.wantH {
				t.Fatalf("unexpected dimensions %dx%d, want %dx%d", res.Width, res.Height, tc.wantW, tc.wantH)
			}
			if len(res.PNG) < 8 || !bytes.Equal(res.PNG[:8], []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}) {
				t.Fatalf("invalid PNG header")
			}
			img, err := png.Decode(bytes.NewReader(res.PNG))
			if err != nil {
				t.Fatalf("png.Decode: %v", err)
			}
			if img.Bounds().Dx() != tc.wantW || img.Bounds().Dy() != tc.wantH {
				t.Fatalf("decoded size mismatch: %v", img.Bounds())
			}
		})
	}
}

func TestRenderPNGSortNeutralZeroAndVisualAudit(t *testing.T) {
	res, err := RenderPNG(RenderRequest{
		ChartType:     "horizontal_bar",
		Title:         "A股板块涨跌",
		Unit:          "%",
		AutoSignColor: true,
		ColorScheme:   "cn",
		Sort:          "desc",
		Categories:    []string{"银行", "半导体", "医疗", "券商"},
		SubLabels:     []string{"512800", "512480", "512010", "512000"},
		Series:        []Series{{Name: "涨跌", Values: []float64{-1.70, 2.96, 0.0, 0.87}}},
	})
	if err != nil {
		t.Fatalf("RenderPNG: %v", err)
	}
	audit := res.VisualAudit
	if audit.ColorScheme != "cn" || audit.PositiveCount != 2 || audit.ZeroCount != 1 || audit.NegativeCount != 1 {
		t.Fatalf("unexpected audit counts: %+v", audit)
	}
	if len(audit.Bars) != 4 {
		t.Fatalf("expected 4 bars in audit, got %d", len(audit.Bars))
	}
	wantOrder := []struct {
		cat   string
		color string
		hex   string
	}{
		{"半导体", "red", "#F04438"},
		{"券商", "red", "#F04438"},
		{"医疗", "neutral_gray", "#64748B"},
		{"银行", "green", "#17B26A"},
	}
	for i, want := range wantOrder {
		got := audit.Bars[i]
		if got.Category != want.cat || got.ColorName != want.color || got.ColorHex != want.hex {
			t.Fatalf("bar[%d] got %+v, want cat=%s color=%s hex=%s", i, got, want.cat, want.color, want.hex)
		}
	}

	usRes, err := RenderPNG(RenderRequest{
		ChartType:     "bar",
		Unit:          "%",
		AutoSignColor: true,
		ColorScheme:   "us",
		Sort:          "asc",
		Categories:    []string{"Up", "Flat", "Down"},
		Series:        []Series{{Name: "Chg", Values: []float64{1.2, 0.0, -0.5}}},
	})
	if err != nil {
		t.Fatalf("RenderPNG us: %v", err)
	}
	if usRes.VisualAudit.Bars[0].Category != "Down" || usRes.VisualAudit.Bars[0].ColorName != "red" {
		t.Fatalf("expected US negative bar to be red first in asc sort, got %+v", usRes.VisualAudit.Bars[0])
	}
	if usRes.VisualAudit.Bars[1].ColorName != "neutral_gray" || usRes.VisualAudit.Bars[2].ColorName != "green" {
		t.Fatalf("unexpected US flat/up colors: %+v", usRes.VisualAudit.Bars)
	}

	// Validation rejects mismatched sub_labels and invalid sort
	if _, err := RenderPNG(RenderRequest{
		Categories: []string{"A", "B"},
		SubLabels:  []string{"only-one"},
		Series:     []Series{{Name: "S", Values: []float64{1, 2}}},
	}); err == nil || !strings.Contains(err.Error(), "sub_labels") {
		t.Fatalf("expected sub_labels validation error, got %v", err)
	}
	if _, err := RenderPNG(RenderRequest{
		Categories: []string{"A", "B"},
		Sort:       "random",
		Series:     []Series{{Name: "S", Values: []float64{1, 2}}},
	}); err == nil || !strings.Contains(err.Error(), "sort") {
		t.Fatalf("expected sort validation error, got %v", err)
	}
}

func TestNiceAxisTicksAndZeroFormatting(t *testing.T) {
	if got := formatChartValue(0.0, "%"); got != "0.00%" {
		t.Fatalf("expected 0.00%%, got %q", got)
	}
	if got := formatChartValue(math.Copysign(0, -1), "%"); got != "0.00%" {
		t.Fatalf("expected 0.00%% for -0.0, got %q", got)
	}
	lo, hi, ticks, step := niceAxisRangeAndTicks(-1.7, 2.96, true, 5)
	if lo > -1.7 || hi < 2.96 || step <= 0 || len(ticks) < 3 || len(ticks) > 10 {
		t.Fatalf("bad nice ticks: lo=%v hi=%v step=%v ticks=%v", lo, hi, step, ticks)
	}
	foundZero := false
	for _, tv := range ticks {
		if tv == 0 {
			foundZero = true
		}
	}
	if !foundZero {
		t.Fatalf("expected 0 tick in %v", ticks)
	}
}

func TestCompositeFaceResolvesASCIIAndCJK(t *testing.T) {
	bundle := loadFontBundle("")
	face, closeFn := makeFaceFromBundle(bundle, 14)
	defer closeFn()
	for _, r := range []rune{'0', '9', '%', '.', '+', '-', 'A', '中'} {
		adv, ok := face.GlyphAdvance(r)
		if r <= 0x7E && (!ok || adv <= 0) {
			t.Fatalf("expected positive glyph advance for ASCII %q, got ok=%v adv=%v", r, ok, adv)
		}
	}
	cf := &compositeFace{
		primary:     basicfont.Face7x13,
		primaryFont: nil,
	}
	if got := cf.pick('0'); got != basicfont.Face7x13 {
		t.Fatalf("expected basicfont for ASCII '0'")
	}
	res, err := RenderPNG(RenderRequest{
		ChartType:     "bar",
		Title:         "板块涨跌 2027-01-02",
		Unit:          "%",
		AutoSignColor: true,
		ColorScheme:   "cn",
		Categories:    []string{"半导体", "银行", "医疗"},
		Series:        []Series{{Name: "涨跌", Values: []float64{1.25, 0.0, -0.88}}},
	})
	if err != nil || len(res.PNG) == 0 {
		t.Fatalf("RenderPNG mixed CJK+digits failed: err=%v len=%d", err, len(res.PNG))
	}
	if res.FontSource == "" {
		t.Fatalf("expected non-empty FontSource")
	}
}
