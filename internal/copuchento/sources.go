package copuchento

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sync/errgroup"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento/internal/feed"
	"github.com/codigos-cruzados/chatisimo/internal/copuchento/internal/store"
)

const (
	// newsMaxAge is the age at which news is too old to post, for a source that brings old entries
	// back.
	newsMaxAge = 48 * time.Hour
	// pendingLifetime is how long an item without an end date waits to be posted.
	pendingLifetime = 24 * time.Hour
	// titleWindow is how long an equal title counts as the same story or offer.
	titleWindow = 14 * 24 * time.Hour
	// itemRetention is how long an item is kept after its source stops listing it.
	itemRetention = 60 * 24 * time.Hour

	maxParallelSources = 4
)

type sourceFormat int

const (
	formatNews sourceFormat = iota
	formatEpic
	formatGiveaways
	formatSteamDeals
	formatVideos
)

// source is a fixed place items come from.
type source struct {
	key    string
	topic  Topic
	name   string
	url    string
	format sourceFormat
	// isDedicated means everything in the source belongs to its topic, whatever the model says.
	isDedicated bool
}

func sources() []source {
	return []source{
		{key: "openai", topic: TopicAI, name: "OpenAI", url: "https://openai.com/news/rss.xml"},
		{key: "deepmind", topic: TopicAI, name: "Google DeepMind", url: "https://deepmind.google/blog/rss.xml"},
		{key: "google-ai", topic: TopicAI, name: "Google", url: "https://blog.google/technology/ai/rss/"},
		{key: "techcrunch-ai", topic: TopicAI, name: "TechCrunch", url: "https://techcrunch.com/category/artificial-intelligence/feed/"},
		{key: "verge-ai", topic: TopicAI, name: "The Verge", url: "https://www.theverge.com/rss/ai-artificial-intelligence/index.xml"},

		{
			key: "epic", topic: TopicFreeGames, name: "Epic Games Store", format: formatEpic, isDedicated: true,
			url: "https://store-site-backend-static.ak.epicgames.com/freeGamesPromotions?locale=es-MX&country=CL&allowCountries=CL",
		},
		{
			key: "gamerpower", topic: TopicFreeGames, name: "GamerPower", format: formatGiveaways, isDedicated: true,
			url: "https://www.gamerpower.com/api/giveaways?type=game&platform=pc",
		},

		{key: "latercera-politica", topic: TopicPolitics, name: "La Tercera", url: "https://www.latercera.com/arc/outboundfeeds/rss/category/politica/?outputType=xml"},
		{key: "ciper", topic: TopicPolitics, name: "CIPER", url: "https://www.ciperchile.cl/feed/"},

		{key: "theclinic", topic: TopicBlunders, name: "The Clinic", url: "https://www.theclinic.cl/feed/"},
		{key: "cooperativa", topic: TopicBlunders, name: "Cooperativa", url: "https://www.cooperativa.cl/noticias/site/tax/port/all/rss_3___1.xml"},
		{key: "latercera", topic: TopicBlunders, name: "La Tercera", url: "https://www.latercera.com/arc/outboundfeeds/rss/?outputType=xml"},

		{key: "ageofempires", topic: TopicAgeOfEmpires, name: "Age of Empires", url: "https://www.ageofempires.com/feed/", isDedicated: true},
		{key: "steam-aoe2", topic: TopicAgeOfEmpires, name: "Steam", url: "https://store.steampowered.com/feeds/news/app/813780/", isDedicated: true},

		{key: "steam-rocket-league", topic: TopicRocketLeague, name: "Steam", url: "https://store.steampowered.com/feeds/news/app/252950/", isDedicated: true},

		{
			key: "youtube-cl", topic: TopicViralVideos, name: "YouTube", format: formatVideos, isDedicated: true,
			url: "https://www.googleapis.com/youtube/v3/videos?part=snippet,contentDetails&chart=mostPopular&regionCode=CL&maxResults=25",
		},

		{key: "3djuegos", topic: TopicGaming, name: "3DJuegos", url: "https://www.3djuegos.com/index.xml"},
		{key: "pcgamer", topic: TopicGaming, name: "PC Gamer", url: "https://www.pcgamer.com/rss/"},

		{
			key: "steam-deals", topic: TopicDeals, name: "Steam", format: formatSteamDeals, isDedicated: true,
			url: "https://store.steampowered.com/api/featuredcategories?cc=cl&l=latam",
		},
	}
}

func findSource(key string) (source, bool) {
	for _, src := range sources() {
		if src.key == key {
			return src, true
		}
	}

	return source{}, false
}

// Sync requests the sources of every subscribed topic that are due and stores what is new. A source
// that fails is logged and does not stop the others.
func (s *Service) Sync(ctx context.Context) error {
	cfg, err := loadSettings(ctx, s.settings)
	if err != nil {
		return err
	}

	topics, err := s.store.SubscribedTopics(ctx)
	if err != nil {
		return fmt.Errorf("sync sources: %w", err)
	}

	for _, raw := range topics {
		topic, topicErr := ParseTopic(raw)
		if topicErr != nil {
			s.logger.WarnContext(ctx, "copuchento subscription to an unknown topic", "topic", raw)

			continue
		}

		release, lockErr := s.lockTopic(ctx, topic)
		if lockErr != nil {
			return lockErr
		}

		s.syncTopic(ctx, cfg, topic)
		release()
	}

	err = s.store.PurgeItems(ctx, s.clock.Now().Add(-itemRetention))
	if err != nil {
		return fmt.Errorf("sync sources: %w", err)
	}

	return nil
}

// syncTopic requests the due sources of topic in parallel. The caller holds the topic lock.
func (s *Service) syncTopic(ctx context.Context, cfg settings, topic Topic) {
	var group errgroup.Group
	group.SetLimit(maxParallelSources)

	for _, src := range sources() {
		if src.topic != topic {
			continue
		}

		group.Go(func() error {
			err := s.syncSource(ctx, cfg, src)
			if err != nil && ctx.Err() == nil {
				s.logger.WarnContext(ctx, "copuchento source sync failed", "source", src.key, "error", err)
			}

			return nil
		})
	}

	// The functions above never return an error.
	_ = group.Wait()
}

func (s *Service) syncSource(ctx context.Context, cfg settings, src source) error {
	header := http.Header{}
	if src.format == formatVideos {
		key, isSet, err := readYouTubeKey(ctx, s.settings)
		if err != nil || !isSet {
			return err
		}
		header.Set("X-Goog-Api-Key", key.Reveal())
	}

	now := s.clock.Now()
	state, err := s.store.GetSourceState(ctx, src.key)
	if err != nil {
		return fmt.Errorf("sync source: %w", err)
	}

	isDue := state.LastAttemptAt.IsZero() || !now.Before(state.LastAttemptAt.Add(cfg.pollInterval))
	if !isDue {
		return nil
	}

	err = s.store.MarkAttempt(ctx, src.key, now)
	if err != nil {
		return fmt.Errorf("sync source: %w", err)
	}

	known := feed.Validators{ETag: state.ETag, LastModified: state.LastModified}
	resp, err := s.feeds.Get(ctx, src.url, known, header)
	if err != nil {
		return fmt.Errorf("sync source: %w", err)
	}

	var items []feed.Item
	if !resp.NotModified {
		items, err = parseSource(src.format, resp.Body, now, cfg.minDiscount)
		if err != nil {
			return fmt.Errorf("sync source: %w", err)
		}
	}

	inserted, err := s.store.SaveSync(ctx, store.Sync{
		SourceKey:    src.key,
		Topic:        string(src.topic),
		Items:        storedItems(src, items, now),
		ETag:         resp.Validators.ETag,
		LastModified: resp.Validators.LastModified,
		Now:          now,
		TitleWindow:  titleWindow,
	})
	if err != nil {
		return fmt.Errorf("sync source: %w", err)
	}

	s.logger.DebugContext(ctx, "copuchento source synced", "source", src.key, "new_items", inserted)

	return nil
}

func parseSource(format sourceFormat, body []byte, now time.Time, minDiscount int) ([]feed.Item, error) {
	switch format {
	case formatNews:
		return feed.ParseNews(body, now) //nolint:wrapcheck // the caller adds the context
	case formatEpic:
		return feed.ParseEpic(body, now) //nolint:wrapcheck // the caller adds the context
	case formatGiveaways:
		return feed.ParseGiveaways(body, now) //nolint:wrapcheck // the caller adds the context
	case formatSteamDeals:
		return feed.ParseSteamDeals(body, now, minDiscount) //nolint:wrapcheck // the caller adds the context
	case formatVideos:
		return feed.ParseVideos(body) //nolint:wrapcheck // the caller adds the context
	default:
		panic(fmt.Sprintf("copuchento: unknown source format %d", format))
	}
}

func storedItems(src source, items []feed.Item, now time.Time) []store.Item {
	stored := make([]store.Item, 0, len(items))
	for _, item := range items {
		expiresAt := item.EndsAt
		if expiresAt.IsZero() {
			expiresAt = now.Add(pendingLifetime)
		}

		stored = append(stored, store.Item{
			Topic:           string(src.topic),
			Key:             item.Key,
			SourceKey:       src.key,
			Title:           item.Title,
			TitleKey:        titleKey(src.topic, item),
			URL:             item.URL,
			Summary:         item.Summary,
			PublishedAt:     item.PublishedAt,
			Store:           item.Store,
			OriginalPrice:   item.OriginalPrice,
			FinalPrice:      item.FinalPrice,
			DiscountPercent: item.DiscountPercent,
			EndsAt:          item.EndsAt,
			VideoChannel:    item.VideoChannel,
			ExpiresAt:       expiresAt,
		})
	}

	return stored
}

// titleKey is equal for two items that tell the same story: same words, whatever the accents, case
// and punctuation. An offer has its own space, because a game free today and on sale next week are
// two offers. A title without letters or digits falls back to the item key.
func titleKey(topic Topic, item feed.Item) string {
	folded := foldText(item.Title)
	if folded == "" {
		return "key:" + item.Key
	}

	switch topic {
	case TopicFreeGames, TopicDeals:
		return string(topic) + ":" + folded
	default:
		return "news:" + folded
	}
}

// foldText lowercases text, drops its accents and leaves single spaces between its words.
func foldText(text string) string {
	stripAccents := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	plain, _, err := transform.String(stripAccents, text)
	if err != nil {
		plain = text
	}

	words := strings.FieldsFunc(strings.ToLower(plain), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})

	return strings.Join(words, " ")
}
