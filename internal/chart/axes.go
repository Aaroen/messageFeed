package chart

import (
	"fmt"
	"image/color"
	"math"
	"sort"
	"strings"
)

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

func computeRawValueRange(series []Series, refs []ReferenceLine, includeZero bool) (float64, float64) {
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
	for _, ref := range refs {
		if ref.Value < minV {
			minV = ref.Value
		}
		if ref.Value > maxV {
			maxV = ref.Value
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
	for i := 1; i < len(labels); i++ {
		if labels[i].y-labels[i-1].y < minGap {
			labels[i].y = labels[i-1].y + minGap
		}
	}
	if overflow := labels[len(labels)-1].y - maxY; overflow > 0 {
		labels[len(labels)-1].y -= overflow
		for i := len(labels) - 2; i >= 0; i-- {
			if labels[i+1].y-labels[i].y < minGap {
				labels[i].y = labels[i+1].y - minGap
			}
		}
	}
	if labels[0].y < minY {
		labels[0].y = minY
		for i := 1; i < len(labels); i++ {
			if labels[i].y-labels[i-1].y < minGap {
				labels[i].y = labels[i-1].y + minGap
			}
		}
	}
}
