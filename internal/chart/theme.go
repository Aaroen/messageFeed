package chart

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"
)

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
