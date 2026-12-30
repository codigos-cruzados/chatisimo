package copuchento

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/codigos-cruzados/chatisimo/internal/platform/config"
)

const (
	minPollInterval    = 5 * time.Minute
	maxPollInterval    = 24 * time.Hour
	maxDailyMax        = 50
	maxDealMinDiscount = 99
	maxJokePromptBytes = 8 << 10
	minutesPerHour     = 60
	clockLayout        = "15:04"
)

// ClockTime is a time of day in minutes after midnight.
type ClockTime int

// QuietHours is a daily range, Start included and End excluded, that may cross midnight. Equal ends
// mean no quiet hours.
type QuietHours struct {
	Start ClockTime
	End   ClockTime
}

// contains reports whether t falls in the range.
func (q QuietHours) contains(t ClockTime) bool {
	if q.Start <= q.End {
		return t >= q.Start && t < q.End
	}

	return t >= q.Start || t < q.End
}

// next returns t, or the end of the range when t falls in it.
func (q QuietHours) next(t ClockTime) ClockTime {
	if q.contains(t) {
		return q.End
	}

	return t
}

// ParsePollInterval accepts a duration from 5m to 24h.
func ParsePollInterval(raw string) (time.Duration, error) {
	parsed, err := time.ParseDuration(raw)
	isInRange := err == nil && parsed >= minPollInterval && parsed <= maxPollInterval
	if !isInRange {
		return 0, &InputError{Field: "poll_interval", Reason: "must be a duration from 5m to 24h"}
	}

	return parsed, nil
}

// ParseDailyMax accepts an integer from 1 to 50.
func ParseDailyMax(raw string) (int, error) {
	parsed, err := strconv.Atoi(raw)
	isInRange := err == nil && parsed >= 1 && parsed <= maxDailyMax
	if !isInRange {
		return 0, &InputError{Field: "daily_max", Reason: "must be an integer from 1 to 50"}
	}

	return parsed, nil
}

// ParseDealMinDiscount accepts an integer percentage from 1 to 99.
func ParseDealMinDiscount(raw string) (int, error) {
	parsed, err := strconv.Atoi(raw)
	isInRange := err == nil && parsed >= 1 && parsed <= maxDealMinDiscount
	if !isInRange {
		return 0, &InputError{Field: "deal_min_discount", Reason: "must be an integer from 1 to 99"}
	}

	return parsed, nil
}

// ParseClockTime accepts a 24-hour HH:MM time.
func ParseClockTime(raw string) (ClockTime, error) {
	parsed, err := time.Parse(clockLayout, raw)
	isStrict := err == nil && len(raw) == len(clockLayout)
	if !isStrict {
		return 0, &InputError{Field: "clock", Reason: "must be a time in HH:MM format (00:00 to 23:59)"}
	}

	return clockTimeOf(parsed), nil
}

func clockTimeOf(t time.Time) ClockTime {
	return ClockTime(t.Hour()*minutesPerHour + t.Minute())
}

// ParseQuietHours accepts two times joined by a hyphen, such as 23:00-09:00.
func ParseQuietHours(raw string) (QuietHours, error) {
	startRaw, endRaw, hasHyphen := strings.Cut(raw, "-")
	start, startErr := ParseClockTime(startRaw)
	end, endErr := ParseClockTime(endRaw)
	if !hasHyphen || startErr != nil || endErr != nil {
		return QuietHours{}, &InputError{Field: "quiet_hours", Reason: "must be a range in HH:MM-HH:MM format"}
	}

	return QuietHours{Start: start, End: end}, nil
}

// ParseJokePrompt accepts 1 to 8192 bytes of text without control characters other than newline
// and returns it trimmed.
func ParseJokePrompt(raw string) (string, error) {
	hasBadRune := strings.ContainsFunc(raw, func(r rune) bool {
		return r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r))
	})
	trimmed := strings.TrimSpace(raw)
	isValid := trimmed != "" && len(raw) <= maxJokePromptBytes && utf8.ValidString(raw) && !hasBadRune
	if !isValid {
		return "", &InputError{Field: "joke_prompt", Reason: "must be 1-8192 bytes of plain text"}
	}

	return trimmed, nil
}

type settings struct {
	pollInterval time.Duration
	dailyMax     int
	quietHours   QuietHours
	ageJokeTime  ClockTime
	rocketTime   ClockTime
	minDiscount  int
	jokePrompt   string
}

// jokeTime returns when the daily joke of topic is due: the configured time, or the end of quiet
// hours when that time falls in them.
func (s settings) jokeTime(topic Topic) ClockTime {
	configured := s.ageJokeTime
	if topic == TopicRocketLeague {
		configured = s.rocketTime
	}

	return s.quietHours.next(configured)
}

// newsLimit returns how many news of topic a channel gets in a day. A topic with a daily joke keeps
// one post of the maximum for it.
func (s settings) newsLimit(topic Topic) int {
	if len(topic.jokeKinds()) > 0 {
		return s.dailyMax - 1
	}

	return s.dailyMax
}

// ValidateSettings reports every stored setting of the module that cannot be read or parsed.
func ValidateSettings(ctx context.Context, reader SettingReader) error {
	_, err := loadSettings(ctx, reader)
	if err != nil {
		return err
	}

	_, _, err = readYouTubeKey(ctx, reader)

	return err
}

func loadSettings(ctx context.Context, reader SettingReader) (settings, error) {
	var out settings

	err := errors.Join(
		readSetting(ctx, reader, SettingPollInterval, DefaultPollInterval, ParsePollInterval, &out.pollInterval),
		readSetting(ctx, reader, SettingDailyMax, DefaultDailyMax, ParseDailyMax, &out.dailyMax),
		readSetting(ctx, reader, SettingQuietHours, DefaultQuietHours, ParseQuietHours, &out.quietHours),
		readSetting(ctx, reader, SettingAgeJokeTime, DefaultAgeJokeTime, ParseClockTime, &out.ageJokeTime),
		readSetting(ctx, reader, SettingRocketLeagueJokeTime, DefaultRocketLeagueJokeTime, ParseClockTime, &out.rocketTime),
		readSetting(ctx, reader, SettingDealMinDiscount, DefaultDealMinDiscount, ParseDealMinDiscount, &out.minDiscount),
		readSetting(ctx, reader, SettingJokePrompt, DefaultJokePrompt, ParseJokePrompt, &out.jokePrompt),
	)
	if err != nil {
		return settings{}, err //nolint:wrapcheck // joins this function's own errors
	}

	return out, nil
}

func readSetting[T any](
	ctx context.Context, reader SettingReader, name, fallback string, parse func(string) (T, error), into *T,
) error {
	raw, err := reader.Get(ctx, name)
	if errors.Is(err, config.ErrNotSet) {
		raw, err = fallback, nil
	}
	if err != nil {
		return fmt.Errorf("read setting %s: %w", name, err)
	}

	parsed, err := parse(raw)
	if err != nil {
		return fmt.Errorf("setting %s: %w", name, err)
	}

	*into = parsed

	return nil
}

// readYouTubeKey returns the YouTube key and whether it is set.
func readYouTubeKey(ctx context.Context, reader SettingReader) (config.Secret, bool, error) {
	key, err := reader.Secret(ctx, SettingYouTubeAPIKey)
	if errors.Is(err, config.ErrNotSet) {
		return config.Secret{}, false, nil
	}
	if err != nil {
		return config.Secret{}, false, fmt.Errorf("read setting %s: %w", SettingYouTubeAPIKey, err)
	}

	return key, true, nil
}
