// Package copuchento is El Copuchento, the news gossip: it follows news, games and videos by topic
// and posts them, with a short joke where it fits, in the channels subscribed to each topic.
package copuchento

import (
	"context"
	"slices"
	"time"

	// The module needs the America/Santiago zone on hosts without a system zone database.
	_ "time/tzdata"

	"github.com/codigos-cruzados/chatisimo/internal/platform/config"
	"github.com/codigos-cruzados/chatisimo/internal/platform/llm"
)

// Setting names and their defaults.
const (
	// SettingPollInterval is how often each source is requested.
	SettingPollInterval = "copuchento.poll_interval"
	// SettingDailyMax is the most posts of one topic a channel gets in a day, daily joke included.
	SettingDailyMax = "copuchento.daily_max"
	// SettingQuietHours is the HH:MM-HH:MM America/Santiago range in which nothing is posted.
	SettingQuietHours = "copuchento.quiet_hours"
	// SettingAgeJokeTime is the HH:MM America/Santiago time of the daily Age of Empires joke.
	SettingAgeJokeTime = "copuchento.age_joke_time"
	// SettingRocketLeagueJokeTime is the HH:MM America/Santiago time of the daily Rocket League joke.
	SettingRocketLeagueJokeTime = "copuchento.rocket_league_joke_time"
	// SettingDealMinDiscount is the smallest discount percentage posted as a deal.
	SettingDealMinDiscount = "copuchento.deal_min_discount"
	// SettingJokePrompt is the part of the system instruction that sets the tone of the jokes.
	SettingJokePrompt = "copuchento.joke_prompt"
	// SettingYouTubeAPIKey is the secret YouTube Data API key that TopicViralVideos needs.
	SettingYouTubeAPIKey = "copuchento.youtube_api_key" //nolint:gosec // a setting name, not a credential

	// DefaultPollInterval is the default of SettingPollInterval.
	DefaultPollInterval = "30m"
	// DefaultDailyMax is the default of SettingDailyMax.
	DefaultDailyMax = "5"
	// DefaultQuietHours is the default of SettingQuietHours.
	DefaultQuietHours = "23:00-09:00"
	// DefaultAgeJokeTime is the default of SettingAgeJokeTime.
	DefaultAgeJokeTime = "20:00"
	// DefaultRocketLeagueJokeTime is the default of SettingRocketLeagueJokeTime.
	DefaultRocketLeagueJokeTime = "21:00"
	// DefaultDealMinDiscount is the default of SettingDealMinDiscount.
	DefaultDealMinDiscount = "75"
	// DefaultJokePrompt is the default of SettingJokePrompt.
	DefaultJokePrompt = "You are El Copuchento, the news gossip of a Chilean group chat of close friends. " +
		"You comment on the news with ONE short, dry, witty joke, the kind a friend drops in the chat.\n" +
		"- The Spanish joke is natural Chilean Spanish with tuteo and light Chilean slang. " +
		"Never use Argentine voseo (vos, tenes, sos, podes, mira vos) or vosotros.\n" + //nolint:misspell // Spanish voseo verb
		"- The English joke is casual American English with the same idea.\n" +
		"- Laugh at the situation, never at a person's body, origin, gender, religion, health, family or orientation.\n" +
		"- Add no facts, numbers, names or accusations that are not in the headline.\n" +
		"- Under 140 characters. No emojis, hashtags, links, mentions or quotes."

	// SantiagoTimezone is the time zone of quiet hours, joke times and daily maximums.
	SantiagoTimezone = "America/Santiago"
)

// Topic is a subject a channel can subscribe to.
type Topic string

// The topics El Copuchento follows.
const (
	TopicAI           Topic = "ia"
	TopicFreeGames    Topic = "juegos-gratis"
	TopicPolitics     Topic = "politica-chile"
	TopicBlunders     Topic = "cagazos-chile"
	TopicAgeOfEmpires Topic = "el-eich"
	TopicRocketLeague Topic = "rocket-league"
	TopicViralVideos  Topic = "videos-virales"
	TopicGaming       Topic = "gamer"
	TopicDeals        Topic = "ofertas"
)

// Topics returns every topic in the order they are shown.
func Topics() []Topic {
	return []Topic{
		TopicAI, TopicFreeGames, TopicPolitics, TopicBlunders, TopicAgeOfEmpires,
		TopicRocketLeague, TopicViralVideos, TopicGaming, TopicDeals,
	}
}

// ParseTopic returns the topic called raw.
func ParseTopic(raw string) (Topic, error) {
	topic := Topic(raw)
	if !slices.Contains(Topics(), topic) {
		return "", &InputError{Field: "topic", Reason: "is unknown"}
	}

	return topic, nil
}

// holdsUnclassified reports whether an item of the topic waits until the model has read it.
func (t Topic) holdsUnclassified() bool {
	return t == TopicPolitics || t == TopicBlunders || t == TopicViralVideos
}

// excludesTragedies reports whether news about a tragedy never appears in the topic.
func (t Topic) excludesTragedies() bool {
	return t == TopicBlunders || t == TopicViralVideos
}

// isGame reports whether the topic is about games, where words such as "dead" are titles.
func (t Topic) isGame() bool {
	return t != TopicAI && t != TopicPolitics && t != TopicBlunders && t != TopicViralVideos
}

// Locale is a language of the posts.
type Locale string

const (
	// LocaleESCL is Chilean Spanish, the default.
	LocaleESCL Locale = "es-CL"
	// LocaleENUS is US English.
	LocaleENUS Locale = "en-US"
)

// ParseLocale returns the locale called raw, or LocaleESCL when raw is empty.
func ParseLocale(raw string) (Locale, error) {
	switch Locale(raw) {
	case "", LocaleESCL:
		return LocaleESCL, nil
	case LocaleENUS:
		return LocaleENUS, nil
	default:
		return "", &InputError{Field: "locale", Reason: "must be es-CL or en-US"}
	}
}

// Verdict is the Pegometro verdict of an AI post: what the news means for the group's jobs.
type Verdict string

const (
	// VerdictSafe means the jobs are safe.
	VerdictSafe Verdict = "safe"
	// VerdictUpdateCV means it is time to update the CV.
	VerdictUpdateCV Verdict = "update_cv"
	// VerdictGone means the jobs are gone.
	VerdictGone Verdict = "gone"
)

// JokeKind is a type of daily game joke.
type JokeKind string

// The types of daily game joke.
const (
	JokeTip          JokeKind = "tip"
	JokeExcuse       JokeKind = "excuse"
	JokeCivilization JokeKind = "civilization"
	JokeDictionary   JokeKind = "dictionary"
	JokeMatchmaking  JokeKind = "matchmaking"
)

// jokeKinds returns the kinds of daily joke of a topic in rotation order, none for a topic without
// a daily joke.
func (t Topic) jokeKinds() []JokeKind {
	switch t {
	case TopicAgeOfEmpires:
		return []JokeKind{JokeTip, JokeExcuse, JokeCivilization}
	case TopicRocketLeague:
		return []JokeKind{JokeTip, JokeExcuse, JokeDictionary, JokeMatchmaking}
	default:
		return nil
	}
}

// Post is one message for a channel. The headline, the link and the prices come from the source;
// only Verdict and Joke come from the model. A field that does not apply is zero.
type Post struct {
	// ID is the same for every attempt to send the post to one channel.
	ID              string
	Topic           Topic
	Locale          Locale
	Title           string
	URL             string
	Source          string
	PublishedAt     time.Time
	Store           string
	OriginalPrice   string
	FinalPrice      string
	DiscountPercent int
	EndsAt          time.Time
	VideoChannel    string
	Verdict         Verdict
	Joke            string
	// JokeKind is set on a daily game joke, which has only Topic, Locale and Joke besides it.
	JokeKind JokeKind
}

// Subscription is one topic a channel receives.
type Subscription struct {
	ChannelID string
	Topic     Topic
	Locale    Locale
}

// GuildScope is the server a caller acts on and whether they may manage it.
type GuildScope struct {
	GuildID        string
	CanManageGuild bool
}

// LatestQuery asks for the latest posts. Topic is optional; without it the topics of ChannelID are
// used, or every topic when the channel has none.
type LatestQuery struct {
	GuildID   string
	ChannelID string
	Topic     Topic
	Locale    Locale
}

// Clock supplies the current instant.
type Clock interface {
	Now() time.Time
}

// SettingReader reads settings and app secrets by name.
type SettingReader interface {
	Get(ctx context.Context, name string) (string, error)
	Secret(ctx context.Context, name string) (config.Secret, error)
}

// PostSender posts to a channel. An error that matches ErrUndeliverable is not retried.
type PostSender interface {
	SendCopucha(ctx context.Context, channelID string, post Post) error
}

// Model answers a request with generated text.
type Model interface {
	GenerateWithMedia(ctx context.Context, req llm.MediaRequest) (string, error)
}
