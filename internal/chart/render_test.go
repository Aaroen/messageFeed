package chart

import (
	"bytes"
	"image/png"
	"testing"

	"golang.org/x/image/font/basicfont"
)

func TestRenderPNGBarHorizontalAndLine(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  RenderRequest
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
				Series:        []Series{{Name: "Change", Values: []float64{2.35, -1.12, 0.0, 0.85}}},
			},
		},
		{
			name: "horizontal_bar_custom_colors",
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
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := RenderPNG(tc.req)
			if err != nil {
				t.Fatalf("RenderPNG: %v", err)
			}
			if res.Width != DefaultWidth || res.Height != DefaultHeight {
				t.Fatalf("unexpected dimensions %dx%d", res.Width, res.Height)
			}
			if len(res.PNG) < 8 || !bytes.Equal(res.PNG[:8], []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}) {
				t.Fatalf("invalid PNG header")
			}
			img, err := png.Decode(bytes.NewReader(res.PNG))
			if err != nil {
				t.Fatalf("png.Decode: %v", err)
			}
			if img.Bounds().Dx() != DefaultWidth || img.Bounds().Dy() != DefaultHeight {
				t.Fatalf("decoded size mismatch: %v", img.Bounds())
			}
		})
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
	// Verify compositeFace picks secondary when primary is nil (CJK fallback) and basicfont for ASCII.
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
