package chart

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const (
	DefaultWidth      = 1280
	DefaultHeight     = 720
	MinWidth          = 640
	MaxWidth          = 2000
	MinHeight         = 400
	MaxHeight         = 1800
	MaxCategories     = 30
	MaxSeries         = 6
	MaxReferenceLines = 6
	MaxAnnotations    = 8
	zeroEps           = 1e-9
)

type Series struct {
	Name      string    `json:"name"`
	Values    []float64 `json:"values"`
	Color     string    `json:"color,omitempty"`
	BarColors []string  `json:"bar_colors,omitempty"`
}

// ReferenceLine draws an editorial horizontal (bar/line) or vertical (horizontal_bar) guide line.
type ReferenceLine struct {
	Value  float64 `json:"value"`
	Label  string  `json:"label,omitempty"`
	Color  string  `json:"color,omitempty"`
	Dashed *bool   `json:"dashed,omitempty"`
}

// Annotation marks a specific data point or bar with a concise editorial callout.
type Annotation struct {
	Category      string `json:"category,omitempty"`
	CategoryIndex *int   `json:"category_index,omitempty"`
	SeriesIndex   int    `json:"series_index,omitempty"`
	Label         string `json:"label"`
	Color         string `json:"color,omitempty"`
}

type RenderRequest struct {
	ChartType      string          `json:"chart_type"`
	Title          string          `json:"title"`
	Subtitle       string          `json:"subtitle,omitempty"`
	Footnote       string          `json:"footnote,omitempty"`
	Unit           string          `json:"unit,omitempty"`
	Theme          string          `json:"theme,omitempty"` // "light" (default) or "dark"
	Categories     []string        `json:"categories"`
	SubLabels      []string        `json:"sub_labels,omitempty"`
	Series         []Series        `json:"series"`
	ReferenceLines []ReferenceLine `json:"reference_lines,omitempty"`
	Annotations    []Annotation    `json:"annotations,omitempty"`
	AutoSignColor  bool            `json:"auto_sign_color,omitempty"`
	ColorScheme    string          `json:"color_scheme,omitempty"` // "cn" (red up / green down) or "us"
	Sort           string          `json:"sort,omitempty"`         // "none" | "desc" | "asc"
	ShowValues     *bool           `json:"show_values,omitempty"`
	ShowSummary    *bool           `json:"show_summary,omitempty"`
	SummaryText    string          `json:"summary_text,omitempty"`
	Width          int             `json:"width,omitempty"`
	Height         int             `json:"height,omitempty"`
	FontPath       string          `json:"-"`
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
	if len(req.ReferenceLines) > MaxReferenceLines {
		return fmt.Errorf("too many reference_lines (%d > %d)", len(req.ReferenceLines), MaxReferenceLines)
	}
	for i, ref := range req.ReferenceLines {
		if math.IsNaN(ref.Value) || math.IsInf(ref.Value, 0) {
			return fmt.Errorf("reference_lines[%d] value must be finite", i)
		}
	}
	if len(req.Annotations) > MaxAnnotations {
		return fmt.Errorf("too many annotations (%d > %d)", len(req.Annotations), MaxAnnotations)
	}
	if len(req.Annotations) > 0 {
		resolved := make([]Annotation, len(req.Annotations))
		for i, ann := range req.Annotations {
			label := strings.TrimSpace(ann.Label)
			if label == "" {
				return fmt.Errorf("annotations[%d] label is required", i)
			}
			if ann.SeriesIndex < 0 || ann.SeriesIndex >= len(req.Series) {
				return fmt.Errorf("annotations[%d] series_index (%d) out of range [0,%d)", i, ann.SeriesIndex, len(req.Series))
			}
			idx := -1
			if ann.CategoryIndex != nil {
				idx = *ann.CategoryIndex
				if idx < 0 || idx >= len(req.Categories) {
					return fmt.Errorf("annotations[%d] category_index (%d) out of range [0,%d)", i, idx, len(req.Categories))
				}
			} else {
				target := strings.TrimSpace(ann.Category)
				if target == "" {
					return fmt.Errorf("annotations[%d] requires category or category_index", i)
				}
				for ci, cat := range req.Categories {
					if strings.TrimSpace(cat) == target {
						idx = ci
						break
					}
				}
				if idx < 0 {
					return fmt.Errorf("annotations[%d] category %q not found in categories", i, target)
				}
			}
			idxCopy := idx
			ann.Label = label
			ann.CategoryIndex = &idxCopy
			resolved[i] = ann
		}
		req.Annotations = resolved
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

	invOrder := make([]int, n)
	for newIdx, oldIdx := range order {
		invOrder[oldIdx] = newIdx
	}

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

	if len(req.Annotations) > 0 {
		remapped := make([]Annotation, len(req.Annotations))
		for i, ann := range req.Annotations {
			if ann.CategoryIndex != nil && *ann.CategoryIndex >= 0 && *ann.CategoryIndex < n {
				newIdx := invOrder[*ann.CategoryIndex]
				ann.CategoryIndex = &newIdx
			}
			remapped[i] = ann
		}
		req.Annotations = remapped
	}
}
