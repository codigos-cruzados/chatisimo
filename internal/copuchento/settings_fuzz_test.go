package copuchento_test

import (
	"strings"
	"testing"
	"time"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
)

func FuzzSettingParsers(f *testing.F) {
	for _, seed := range []string{"30m", "5", "23:00-09:00", "20:00", "75", "", "-", "24:00", "9:00", "1e9h", "\u202e"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		interval, err := copuchento.ParsePollInterval(raw)
		if err == nil && (interval < 5*time.Minute || interval > 24*time.Hour) {
			t.Errorf("ParsePollInterval(%q) = %v", raw, interval)
		}
		dailyMax, err := copuchento.ParseDailyMax(raw)
		if err == nil && (dailyMax < 1 || dailyMax > 50) {
			t.Errorf("ParseDailyMax(%q) = %d", raw, dailyMax)
		}
		discount, err := copuchento.ParseDealMinDiscount(raw)
		if err == nil && (discount < 1 || discount > 99) {
			t.Errorf("ParseDealMinDiscount(%q) = %d", raw, discount)
		}
		quiet, err := copuchento.ParseQuietHours(raw)
		if err == nil && (quiet.Start < 0 || quiet.Start >= 1440 || quiet.End < 0 || quiet.End >= 1440) {
			t.Errorf("ParseQuietHours(%q) = %+v", raw, quiet)
		}
		clock, err := copuchento.ParseClockTime(raw)
		if err == nil && (clock < 0 || clock >= 1440 || len(raw) != 5) {
			t.Errorf("ParseClockTime(%q) = %d", raw, clock)
		}
		prompt, err := copuchento.ParseJokePrompt(raw)
		if err == nil && (prompt == "" || prompt != strings.TrimSpace(raw)) {
			t.Errorf("ParseJokePrompt(%q) = %q", raw, prompt)
		}
	})
}
