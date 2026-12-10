package service

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"messagefeed/internal/domain"
)

const defaultProactiveTimezone = "Asia/Shanghai"

func normalizeClockHHMM(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	parts := strings.Split(trimmed, ":")
	if len(parts) != 2 {
		return "", fmt.Errorf("%w: quiet hours time must be HH:MM", domain.ErrInvalidInput)
	}
	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return "", fmt.Errorf("%w: invalid hour in %q", domain.ErrInvalidInput, raw)
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return "", fmt.Errorf("%w: invalid minute in %q", domain.ErrInvalidInput, raw)
	}
	return fmt.Sprintf("%02d:%02d", hour, minute), nil
}

func normalizeProactiveTimezone(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultProactiveTimezone, nil
	}
	if _, err := time.LoadLocation(trimmed); err != nil {
		return "", fmt.Errorf("%w: invalid timezone %q", domain.ErrInvalidInput, raw)
	}
	return trimmed, nil
}

func loadLocationOrUTC(tz string) *time.Location {
	trimmed := strings.TrimSpace(tz)
	if trimmed == "" {
		trimmed = defaultProactiveTimezone
	}
	loc, err := time.LoadLocation(trimmed)
	if err != nil {
		return time.UTC
	}
	return loc
}

func parseClockMinutes(raw string, fallback int) int {
	normalized, err := normalizeClockHHMM(raw)
	if err != nil {
		return fallback
	}
	parts := strings.Split(normalized, ":")
	h, _ := strconv.Atoi(parts[0])
	m, _ := strconv.Atoi(parts[1])
	return h*60 + m
}

// IsInQuietHours returns true and the UTC resume time when quiet hours are enabled and cover `now`.
// Quiet hours are disabled unless `pref.QuietHoursEnabled` is explicitly true.
func IsInQuietHours(now time.Time, pref domain.AgentNotificationPreference) (bool, time.Time) {
	if !pref.QuietHoursEnabled {
		return false, time.Time{}
	}
	startMin := parseClockMinutes(pref.QuietHoursStart, 23*60)
	endMin := parseClockMinutes(pref.QuietHoursEnd, 8*60)
	if startMin == endMin {
		return false, time.Time{}
	}

	loc := loadLocationOrUTC(pref.QuietHoursTimezone)
	localNow := now.In(loc)
	curMin := localNow.Hour()*60 + localNow.Minute()

	inWindow := false
	var resumeLocal time.Time
	dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	if startMin < endMin {
		// Same-day window, e.g. 13:00 - 15:00.
		if curMin >= startMin && curMin < endMin {
			inWindow = true
			resumeLocal = dayStart.Add(time.Duration(endMin) * time.Minute)
		}
	} else {
		// Overnight window, e.g. 23:00 - 08:00.
		if curMin >= startMin {
			inWindow = true
			resumeLocal = dayStart.AddDate(0, 0, 1).Add(time.Duration(endMin) * time.Minute)
		} else if curMin < endMin {
			inWindow = true
			resumeLocal = dayStart.Add(time.Duration(endMin) * time.Minute)
		}
	}
	if !inWindow {
		return false, time.Time{}
	}
	return true, resumeLocal.UTC()
}

// NextProactiveRunTime calculates the next scheduled UTC time strictly after `after`.
// Supports `every:<duration>` (minimum 5m, e.g. `every:2h`) or standard 5-field cron expressions.
func NextProactiveRunTime(scheduleExpr, timezone string, after time.Time) (time.Time, error) {
	expr := strings.TrimSpace(scheduleExpr)
	if expr == "" {
		return time.Time{}, fmt.Errorf("%w: schedule_cron is required", domain.ErrInvalidInput)
	}
	if strings.HasPrefix(strings.ToLower(expr), "every:") {
		durStr := strings.TrimSpace(expr[len("every:"):])
		dur, err := time.ParseDuration(durStr)
		if err != nil {
			return time.Time{}, fmt.Errorf("%w: invalid interval %q", domain.ErrInvalidInput, expr)
		}
		if dur < 5*time.Minute {
			return time.Time{}, fmt.Errorf("%w: interval must be at least 5m", domain.ErrInvalidInput)
		}
		return after.UTC().Add(dur), nil
	}

	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return time.Time{}, fmt.Errorf("%w: cron expression must have 5 fields or use every:<duration>", domain.ErrInvalidInput)
	}

	minutes, err := parseCronField(fields[0], 0, 59, false)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid cron minute: %v", domain.ErrInvalidInput, err)
	}
	hours, err := parseCronField(fields[1], 0, 23, false)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid cron hour: %v", domain.ErrInvalidInput, err)
	}
	days, err := parseCronField(fields[2], 1, 31, false)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid cron day-of-month: %v", domain.ErrInvalidInput, err)
	}
	months, err := parseCronField(fields[3], 1, 12, false)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid cron month: %v", domain.ErrInvalidInput, err)
	}
	dows, err := parseCronField(fields[4], 0, 6, true)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid cron day-of-week: %v", domain.ErrInvalidInput, err)
	}

	loc, err := time.LoadLocation(strings.TrimSpace(defaultString(timezone, defaultProactiveTimezone)))
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: invalid timezone %q", domain.ErrInvalidInput, timezone)
	}

	domWildcard := fields[2] == "*"
	dowWildcard := fields[4] == "*"

	candidate := after.In(loc).Truncate(time.Minute).Add(time.Minute)
	limit := candidate.AddDate(1, 0, 0)

	for !candidate.After(limit) {
		if !months[int(candidate.Month())] {
			candidate = time.Date(candidate.Year(), candidate.Month()+1, 1, 0, 0, 0, 0, loc)
			continue
		}
		dayMatch := days[candidate.Day()]
		dowMatch := dows[int(candidate.Weekday())]
		validDay := false
		if domWildcard && dowWildcard {
			validDay = true
		} else if domWildcard {
			validDay = dowMatch
		} else if dowWildcard {
			validDay = dayMatch
		} else {
			validDay = dayMatch || dowMatch
		}
		if !validDay {
			candidate = time.Date(candidate.Year(), candidate.Month(), candidate.Day()+1, 0, 0, 0, 0, loc)
			continue
		}
		if !hours[candidate.Hour()] {
			candidate = candidate.Truncate(time.Hour).Add(time.Hour)
			continue
		}
		if minutes[candidate.Minute()] {
			return candidate.UTC(), nil
		}
		candidate = candidate.Add(time.Minute)
	}

	return time.Time{}, fmt.Errorf("%w: no matching cron run time within 1 year", domain.ErrInvalidInput)
}

func parseCronField(field string, minVal, maxVal int, mapSevenToZero bool) (map[int]bool, error) {
	result := make(map[int]bool)
	parts := strings.Split(field, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("empty token")
		}
		step := 1
		rangePart := part
		if slashIdx := strings.IndexByte(part, '/'); slashIdx >= 0 {
			rangePart = part[:slashIdx]
			stepStr := part[slashIdx+1:]
			parsedStep, err := strconv.Atoi(stepStr)
			if err != nil || parsedStep < 1 {
				return nil, fmt.Errorf("invalid step %q", stepStr)
			}
			step = parsedStep
		}

		startVal, endVal := minVal, maxVal
		if rangePart != "*" {
			if dashIdx := strings.IndexByte(rangePart, '-'); dashIdx >= 0 {
				s, err1 := strconv.Atoi(rangePart[:dashIdx])
				e, err2 := strconv.Atoi(rangePart[dashIdx+1:])
				if err1 != nil || err2 != nil {
					return nil, fmt.Errorf("invalid range %q", rangePart)
				}
				startVal, endVal = s, e
			} else {
				v, err := strconv.Atoi(rangePart)
				if err != nil {
					return nil, fmt.Errorf("invalid value %q", rangePart)
				}
				startVal = v
				if strings.Contains(part, "/") {
					endVal = maxVal
				} else {
					endVal = v
				}
			}
		}

		if mapSevenToZero && endVal == 7 && startVal == 7 {
			startVal, endVal = 0, 0
		}
		if startVal < minVal || startVal > endVal || (endVal > maxVal && !(mapSevenToZero && endVal == 7)) {
			return nil, fmt.Errorf("out of range %d-%d", startVal, endVal)
		}
		for v := startVal; v <= endVal; v += step {
			actual := v
			if mapSevenToZero && actual == 7 {
				actual = 0
			}
			result[actual] = true
		}
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("empty field")
	}
	return result, nil
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return strings.TrimSpace(value)
}
