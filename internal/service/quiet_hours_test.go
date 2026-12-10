package service

import (
	"testing"
	"time"

	"messagefeed/internal/domain"
)

func TestIsInQuietHours(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")

	t.Run("disabled by default returns false", func(t *testing.T) {
		pref := domain.AgentNotificationPreference{
			QuietHoursEnabled:  false,
			QuietHoursStart:    "23:00",
			QuietHoursEnd:      "08:00",
			QuietHoursTimezone: "Asia/Shanghai",
		}
		now := time.Date(2026, 12, 10, 23, 30, 0, 0, shanghai)
		active, _ := IsInQuietHours(now, pref)
		if active {
			t.Fatal("expected quiet hours disabled when QuietHoursEnabled is false")
		}
	})

	t.Run("overnight window before midnight defers to next morning", func(t *testing.T) {
		pref := domain.AgentNotificationPreference{
			QuietHoursEnabled:  true,
			QuietHoursStart:    "23:00",
			QuietHoursEnd:      "08:00",
			QuietHoursTimezone: "Asia/Shanghai",
		}
		now := time.Date(2026, 12, 10, 23, 30, 0, 0, shanghai)
		active, resumeAt := IsInQuietHours(now, pref)
		if !active {
			t.Fatal("expected quiet hours active at 23:30")
		}
		want := time.Date(2026, 12, 11, 8, 0, 0, 0, shanghai).UTC()
		if !resumeAt.Equal(want) {
			t.Fatalf("resumeAt = %v, want %v", resumeAt, want)
		}
	})

	t.Run("overnight window after midnight defers to same day morning", func(t *testing.T) {
		pref := domain.AgentNotificationPreference{
			QuietHoursEnabled:  true,
			QuietHoursStart:    "23:00",
			QuietHoursEnd:      "08:00",
			QuietHoursTimezone: "Asia/Shanghai",
		}
		now := time.Date(2026, 12, 11, 6, 15, 0, 0, shanghai)
		active, resumeAt := IsInQuietHours(now, pref)
		if !active {
			t.Fatal("expected quiet hours active at 06:15")
		}
		want := time.Date(2026, 12, 11, 8, 0, 0, 0, shanghai).UTC()
		if !resumeAt.Equal(want) {
			t.Fatalf("resumeAt = %v, want %v", resumeAt, want)
		}
	})

	t.Run("daytime outside overnight window returns false", func(t *testing.T) {
		pref := domain.AgentNotificationPreference{
			QuietHoursEnabled:  true,
			QuietHoursStart:    "23:00",
			QuietHoursEnd:      "08:00",
			QuietHoursTimezone: "Asia/Shanghai",
		}
		now := time.Date(2026, 12, 11, 10, 0, 0, 0, shanghai)
		active, _ := IsInQuietHours(now, pref)
		if active {
			t.Fatal("expected quiet hours inactive at 10:00")
		}
	})

	t.Run("same day window works", func(t *testing.T) {
		pref := domain.AgentNotificationPreference{
			QuietHoursEnabled:  true,
			QuietHoursStart:    "13:00",
			QuietHoursEnd:      "14:30",
			QuietHoursTimezone: "Asia/Shanghai",
		}
		now := time.Date(2026, 12, 11, 13, 45, 0, 0, shanghai)
		active, resumeAt := IsInQuietHours(now, pref)
		if !active {
			t.Fatal("expected quiet hours active at 13:45")
		}
		want := time.Date(2026, 12, 11, 14, 30, 0, 0, shanghai).UTC()
		if !resumeAt.Equal(want) {
			t.Fatalf("resumeAt = %v, want %v", resumeAt, want)
		}
	})
}

func TestNextProactiveRunTime(t *testing.T) {
	shanghai, _ := time.LoadLocation("Asia/Shanghai")

	t.Run("every interval", func(t *testing.T) {
		base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		next, err := NextProactiveRunTime("every:2h", "Asia/Shanghai", base)
		if err != nil {
			t.Fatalf("NextProactiveRunTime error: %v", err)
		}
		if !next.Equal(base.Add(2 * time.Hour)) {
			t.Fatalf("next = %v, want %v", next, base.Add(2*time.Hour))
		}
	})

	t.Run("daily cron 08:00 Asia/Shanghai", func(t *testing.T) {
		base := time.Date(2026, 12, 10, 9, 0, 0, 0, shanghai)
		next, err := NextProactiveRunTime("0 8 * * *", "Asia/Shanghai", base)
		if err != nil {
			t.Fatalf("NextProactiveRunTime error: %v", err)
		}
		want := time.Date(2026, 12, 11, 8, 0, 0, 0, shanghai).UTC()
		if !next.Equal(want) {
			t.Fatalf("next = %v, want %v", next, want)
		}
	})

	t.Run("invalid short interval rejected", func(t *testing.T) {
		if _, err := NextProactiveRunTime("every:30s", "Asia/Shanghai", time.Now()); err == nil {
			t.Fatal("expected error for <5m interval")
		}
	})
}
