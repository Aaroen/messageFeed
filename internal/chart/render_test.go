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
			name: "vertical_bar_light_default_cn_zero",
			req: RenderRequest{
				ChartType:     "bar",
				Title:         "A-Share Sectors",
				Subtitle:      "2026-12-31 close",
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
				Theme:         "dark",
				Unit:          "%",
				AutoSignColor: true,
				ColorScheme:   "us",
				Categories:    []string{"Energy", "Finance", "Semi"},
				Series:        []Series{{Name: "Chg", Values: []float64{1.05, 0.44, -0.67}}},
			},
			wantW: DefaultWidth,
			wantH: 520,
		},
		{
			name: "horizontal_bar_auto_height_scaled_with_sublabels",
			req: RenderRequest{
				ChartType:     "horizontal_bar",
				Title:         "12 Sectors",
				Unit:          "%",
				AutoSignColor: true,
				ColorScheme:   "cn",
				Categories:    []string{"S1", "S2", "S3", "S4", "S5", "S6", "S7", "S8", "S9", "S10", "S11", "S12"},
				SubLabels:     []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"},
				Series:        []Series{{Name: "Chg", Values: []float64{3.1, 2.5, 1.9, 1.2, 0.8, 0.2, 0, -0.3, -0.7, -1.1, -1.5, -2.2}}},
			},
			wantW: DefaultWidth,
			wantH: 240 + 12*72,
		},
		{
			name: "line_multi_series_direct_labels",
			req: RenderRequest{
				ChartType:  "line",
				Title:      "Index Trend",
				Categories: []string{"12-23", "12-24", "12-25", "12-28", "12-29"},
				Series: []Series{
					{Name: "CSI300", Values: []float64{3929, 3930, 3902, 3900, 3945}},
					{Name: "HSTECH", Values: []float64{3592, 3621, 3600, 3495, 3550}},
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
	wantLight := []struct {
		cat   string
		color string
		hex   string
	}{
		{"半导体", "red", "#C83E37"},
		{"券商", "red", "#C83E37"},
		{"医疗", "neutral_gray", "#94A3B8"},
		{"银行", "green", "#1B835A"},
	}
	for i, want := range wantLight {
		got := audit.Bars[i]
		if got.Category != want.cat || got.ColorName != want.color || got.ColorHex != want.hex {
			t.Fatalf("light bar[%d] got %+v, want cat=%s color=%s hex=%s", i, got, want.cat, want.color, want.hex)
		}
	}

	darkRes, err := RenderPNG(RenderRequest{
		ChartType:     "horizontal_bar",
		Theme:         "dark",
		Unit:          "%",
		AutoSignColor: true,
		ColorScheme:   "cn",
		Sort:          "desc",
		Categories:    []string{"Up", "Flat", "Down"},
		Series:        []Series{{Name: "Chg", Values: []float64{1.2, 0.0, -0.5}}},
	})
	if err != nil {
		t.Fatalf("RenderPNG dark: %v", err)
	}
	if darkRes.VisualAudit.Bars[0].ColorHex != "#D94E45" ||
		darkRes.VisualAudit.Bars[1].ColorHex != "#636366" ||
		darkRes.VisualAudit.Bars[2].ColorHex != "#26A170" {
		t.Fatalf("unexpected dark palette bars: %+v", darkRes.VisualAudit.Bars)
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

	pal := resolveTheme("light")
	reqNoZero := RenderRequest{ChartType: "bar", AutoSignColor: true, ColorScheme: "cn", Series: []Series{{Name: "Chg", Values: []float64{1.0, -1.0}}}}
	itemsNoZero := buildHeaderLegendItems(pal, reqNoZero, ChartVisualAudit{PositiveCount: 1, NegativeCount: 1, ZeroCount: 0})
	if len(itemsNoZero) != 2 {
		t.Fatalf("expected 2 legend items (omitting flat), got %+v", itemsNoZero)
	}
	itemsWithZero := buildHeaderLegendItems(pal, reqNoZero, ChartVisualAudit{PositiveCount: 1, NegativeCount: 1, ZeroCount: 1})
	if len(itemsWithZero) != 3 {
		t.Fatalf("expected 3 legend items (including flat), got %+v", itemsWithZero)
	}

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

func TestRenderPNGReferenceLinesAndAnnotations(t *testing.T) {
	idx2 := 2
	// Reference line expands axis bounds cleanly beyond series range
	minV, maxV := computeRawValueRange(
		[]Series{{Name: "CSI300", Values: []float64{3900, 3920, 3945}}},
		[]ReferenceLine{{Value: 4050, Label: "目标位 4050"}},
		false,
	)
	if minV != 3900 || maxV != 4050 {
		t.Fatalf("expected reference line to expand bounds to [3900,4050], got [%v,%v]", minV, maxV)
	}

	// Sort remaps resolved annotation CategoryIndex accurately
	sortReq := RenderRequest{
		ChartType:  "horizontal_bar",
		Sort:       "desc",
		Categories: []string{"银行", "半导体", "医疗"},
		Series:     []Series{{Name: "涨跌", Values: []float64{-1.2, 2.8, 0.5}}},
		Annotations: []Annotation{
			{Category: "半导体", Label: "领涨"},
			{CategoryIndex: &idx2, Label: "温和"},
		},
	}
	if err := validateRequest(&sortReq); err != nil {
		t.Fatalf("validateRequest: %v", err)
	}
	sortRequestData(&sortReq)
	if sortReq.Categories[0] != "半导体" || *sortReq.Annotations[0].CategoryIndex != 0 {
		tags := []int{-1, -1}
		for i, a := range sortReq.Annotations {
			if a.CategoryIndex != nil {
				tags[i] = *a.CategoryIndex
			}
		}
		t.Fatalf("expected annotation 0 remapped to 半导体(0), got cats=%v idxs=%v", sortReq.Categories, tags)
	}
	if sortReq.Categories[1] != "医疗" || *sortReq.Annotations[1].CategoryIndex != 1 {
		t.Fatalf("expected annotation 1 remapped to 医疗(1), got cats=%v idx=%d", sortReq.Categories, *sortReq.Annotations[1].CategoryIndex)
	}

	// Render line chart with reference line + annotations
	lineRes, err := RenderPNG(RenderRequest{
		ChartType:      "line",
		Title:          "沪深300走势",
		Categories:     []string{"12-23", "12-24", "12-25", "12-28", "12-31"},
		Series:         []Series{{Name: "沪深300", Values: []float64{3929, 3930, 3902, 3900, 3945}}},
		ReferenceLines: []ReferenceLine{{Value: 3915, Label: "MA20 3915"}},
		Annotations: []Annotation{
			{Category: "12-25", Label: "政策发布"},
			{Category: "12-31", Label: "年末拉升"},
		},
	})
	if err != nil || len(lineRes.PNG) == 0 {
		t.Fatalf("line chart with ref/ann failed: err=%v len=%d", err, len(lineRes.PNG))
	}

	// Render bar and horizontal_bar with reference line + annotations
	hbarRes, err := RenderPNG(RenderRequest{
		ChartType:      "horizontal_bar",
		Title:          "板块排行",
		Unit:           "%",
		AutoSignColor:  true,
		Sort:           "desc",
		Categories:     []string{"医疗", "半导体", "银行"},
		Series:         []Series{{Name: "涨跌", Values: []float64{2.96, 1.40, -1.70}}},
		ReferenceLines: []ReferenceLine{{Value: 0.89, Label: "均值 +0.89%"}},
		Annotations:    []Annotation{{Category: "医疗", Label: "领涨"}},
	})
	if err != nil || len(hbarRes.PNG) == 0 {
		t.Fatalf("hbar chart with ref/ann failed: err=%v len=%d", err, len(hbarRes.PNG))
	}

	solid := false
	barRes, err := RenderPNG(RenderRequest{
		ChartType:      "bar",
		Unit:           "%",
		AutoSignColor:  true,
		Categories:     []string{"A", "B", "C"},
		Series:         []Series{{Name: "Chg", Values: []float64{2.0, 0.5, -1.0}}},
		ReferenceLines: []ReferenceLine{{Value: 1.5, Label: "阈值", Dashed: &solid}},
		Annotations:    []Annotation{{Category: "A", Label: "新高"}},
	})
	if err != nil || len(barRes.PNG) == 0 {
		t.Fatalf("bar chart with ref/ann failed: err=%v len=%d", err, len(barRes.PNG))
	}

	// Validation errors
	badIdx := 9
	for _, tc := range []struct {
		name string
		req  RenderRequest
		want string
	}{
		{
			name: "unknown_category",
			req: RenderRequest{
				Categories:  []string{"A", "B"},
				Series:      []Series{{Name: "S", Values: []float64{1, 2}}},
				Annotations: []Annotation{{Category: "MISSING", Label: "x"}},
			},
			want: "not found",
		},
		{
			name: "out_of_range_index",
			req: RenderRequest{
				Categories:  []string{"A", "B"},
				Series:      []Series{{Name: "S", Values: []float64{1, 2}}},
				Annotations: []Annotation{{CategoryIndex: &badIdx, Label: "x"}},
			},
			want: "category_index",
		},
		{
			name: "empty_annotation_label",
			req: RenderRequest{
				Categories:  []string{"A", "B"},
				Series:      []Series{{Name: "S", Values: []float64{1, 2}}},
				Annotations: []Annotation{{Category: "A", Label: "  "}},
			},
			want: "label is required",
		},
		{
			name: "too_many_reference_lines",
			req: RenderRequest{
				Categories:     []string{"A"},
				Series:         []Series{{Name: "S", Values: []float64{1}}},
				ReferenceLines: make([]ReferenceLine, MaxReferenceLines+1),
			},
			want: "reference_lines",
		},
		{
			name: "too_many_annotations",
			req: RenderRequest{
				Categories:  []string{"A"},
				Series:      []Series{{Name: "S", Values: []float64{1}}},
				Annotations: make([]Annotation, MaxAnnotations+1),
			},
			want: "annotations",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := RenderPNG(tc.req); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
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
	if lo != -2 || hi != 3 || step != 1 || len(ticks) != 6 {
		t.Fatalf("expected tight ticks [-2..3] step 1, got lo=%v hi=%v step=%v ticks=%v", lo, hi, step, ticks)
	}
}

func TestCompositeFaceResolvesASCIIAndCJK(t *testing.T) {
	fonts := loadFontSet("")
	face, closeFn := makeFaceFromBundle(fonts.regular, 14)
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
