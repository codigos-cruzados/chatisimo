package copuchento

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento/internal/feed"
	"github.com/codigos-cruzados/chatisimo/internal/copuchento/internal/store"
)

const (
	// DefaultTickInterval is how often Run looks for due sources, posts and daily jokes.
	DefaultTickInterval = time.Minute

	releaseTimeout = 5 * time.Second
	// latestTimeout bounds the slow part of Latest: the sources and the model.
	latestTimeout = 9 * time.Second
	// dispatchBudget and latestBudget are the most questions to the model about one topic in a
	// Dispatch and in a Latest.
	dispatchBudget = 20
	latestBudget   = 6

	maxLatestPosts   = 5
	latestCandidates = 20
	pendingBatch     = 50
)

// Deps are the collaborators of Service. Pool, Settings, Clock, Sender and Logger are required.
type Deps struct {
	Pool     *pgxpool.Pool
	Settings SettingReader
	Clock    Clock
	Sender   PostSender
	// Model is optional. Without it items follow the rules for an unavailable model.
	Model Model
	// HTTPClient is optional and reaches the sources.
	HTTPClient *http.Client
	Logger     *slog.Logger
	// TickInterval is optional and defaults to DefaultTickInterval.
	TickInterval time.Duration
}

// Service follows the sources, keeps the subscriptions and posts the news. It is safe for
// concurrent use.
type Service struct {
	store        *store.Store
	feeds        *feed.Client
	httpClient   *http.Client
	settings     SettingReader
	clock        Clock
	sender       PostSender
	model        Model
	logger       *slog.Logger
	location     *time.Location
	tickInterval time.Duration

	// topicLocks holds one token per topic, so each topic is synced and classified by one caller at
	// a time.
	topicLocks map[Topic]chan struct{}

	modelMu          sync.Mutex
	modelPausedUntil time.Time
}

// New validates deps and builds a Service. It does no I/O.
func New(deps Deps) (*Service, error) {
	var problems []error
	if deps.Pool == nil {
		problems = append(problems, &InputError{Field: "deps.Pool", Reason: "is required"})
	}
	if deps.Settings == nil {
		problems = append(problems, &InputError{Field: "deps.Settings", Reason: "is required"})
	}
	if deps.Clock == nil {
		problems = append(problems, &InputError{Field: "deps.Clock", Reason: "is required"})
	}
	if deps.Sender == nil {
		problems = append(problems, &InputError{Field: "deps.Sender", Reason: "is required"})
	}
	if deps.Logger == nil {
		problems = append(problems, &InputError{Field: "deps.Logger", Reason: "is required"})
	}
	if deps.TickInterval < 0 {
		problems = append(problems, &InputError{Field: "deps.TickInterval", Reason: "must not be negative"})
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...) //nolint:wrapcheck // joins this function's own errors
	}

	location, err := time.LoadLocation(SantiagoTimezone)
	if err != nil {
		return nil, fmt.Errorf("copuchento: load time zone: %w", err)
	}

	itemStore, err := store.New(deps.Pool)
	if err != nil {
		return nil, fmt.Errorf("copuchento: %w", err)
	}

	httpClient := deps.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	}
	feeds, err := feed.NewClient(httpClient)
	if err != nil {
		return nil, fmt.Errorf("copuchento: %w", err)
	}

	tickInterval := deps.TickInterval
	if tickInterval == 0 {
		tickInterval = DefaultTickInterval
	}

	topicLocks := make(map[Topic]chan struct{}, len(Topics()))
	for _, topic := range Topics() {
		topicLocks[topic] = make(chan struct{}, 1)
	}

	svc := &Service{
		store:        itemStore,
		feeds:        feeds,
		httpClient:   httpClient,
		settings:     deps.Settings,
		clock:        deps.Clock,
		sender:       deps.Sender,
		model:        deps.Model,
		logger:       deps.Logger,
		location:     location,
		tickInterval: tickInterval,
		topicLocks:   topicLocks,
	}

	return svc, nil
}

// lockTopic waits for the token of topic and returns the function that gives it back.
func (s *Service) lockTopic(ctx context.Context, topic Topic) (func(), error) {
	lock, isKnown := s.topicLocks[topic]
	if !isKnown {
		return nil, &InputError{Field: "topic", Reason: "is unknown"}
	}

	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("copuchento: wait for topic: %w", ctx.Err())
	}
}

func (s *Service) authorize(scope GuildScope) error {
	if !scope.CanManageGuild {
		return ErrForbidden
	}

	return validateSnowflake("guild_id", scope.GuildID)
}

func validateSnowflake(field, raw string) error {
	id, err := strconv.ParseUint(raw, 10, 64)
	isCanonical := err == nil && id > 0 && strconv.FormatUint(id, 10) == raw
	if !isCanonical {
		return &InputError{Field: field, Reason: "is not a Discord ID"}
	}

	return nil
}

// Subscribe makes sub.ChannelID receive sub.Topic from now on. Subscribing again only changes the
// locale. It returns ErrForbidden without permission and ErrTopicUnavailable for a topic whose app
// secret is not set.
func (s *Service) Subscribe(ctx context.Context, scope GuildScope, sub Subscription) (Subscription, error) {
	err := s.authorize(scope)
	if err != nil {
		return Subscription{}, err
	}

	topic, topicErr := ParseTopic(string(sub.Topic))
	locale, localeErr := ParseLocale(string(sub.Locale))
	err = errors.Join(validateSnowflake("channel_id", sub.ChannelID), topicErr, localeErr)
	if err != nil {
		return Subscription{}, err //nolint:wrapcheck // joins this function's own errors
	}

	isAvailable, err := s.isAvailable(ctx, topic)
	if err != nil {
		return Subscription{}, err
	}
	if !isAvailable {
		return Subscription{}, ErrTopicUnavailable
	}

	err = s.store.PutSubscription(ctx, store.Subscription{
		GuildID:   scope.GuildID,
		ChannelID: sub.ChannelID,
		Topic:     string(topic),
		Locale:    string(locale),
		CreatedAt: s.clock.Now(),
	})
	if err != nil {
		return Subscription{}, fmt.Errorf("subscribe: %w", err)
	}

	s.logger.InfoContext(ctx, "copuchento channel subscribed", "topic", string(topic))

	return Subscription{ChannelID: sub.ChannelID, Topic: topic, Locale: locale}, nil
}

// Unsubscribe stops topic in the channel, or every topic when topic is empty. It returns
// ErrForbidden without permission and ErrNotSubscribed when there is nothing to stop.
func (s *Service) Unsubscribe(ctx context.Context, scope GuildScope, channelID string, topic Topic) error {
	err := s.authorize(scope)
	if err != nil {
		return err
	}

	var topicErr error
	if topic != "" {
		_, topicErr = ParseTopic(string(topic))
	}
	err = errors.Join(validateSnowflake("channel_id", channelID), topicErr)
	if err != nil {
		return err //nolint:wrapcheck // joins this function's own errors
	}

	removed, err := s.store.DeleteSubscriptions(ctx, scope.GuildID, channelID, string(topic))
	if err != nil {
		return fmt.Errorf("unsubscribe: %w", err)
	}
	if removed == 0 {
		return ErrNotSubscribed
	}

	s.logger.InfoContext(ctx, "copuchento channel unsubscribed", "removed", removed)

	return nil
}

// Subscriptions returns the subscriptions of the server, ordered by channel. It returns
// ErrForbidden without permission.
func (s *Service) Subscriptions(ctx context.Context, scope GuildScope) ([]Subscription, error) {
	err := s.authorize(scope)
	if err != nil {
		return nil, err
	}

	stored, err := s.store.GuildSubscriptions(ctx, scope.GuildID)
	if err != nil {
		return nil, fmt.Errorf("list subscriptions: %w", err)
	}

	subs := make([]Subscription, 0, len(stored))
	for _, sub := range stored {
		subs = append(subs, Subscription{ChannelID: sub.ChannelID, Topic: Topic(sub.Topic), Locale: Locale(sub.Locale)})
	}

	return subs, nil
}

func (s *Service) isAvailable(ctx context.Context, topic Topic) (bool, error) {
	if topic != TopicViralVideos {
		return true, nil
	}

	_, isSet, err := readYouTubeKey(ctx, s.settings)

	return isSet, err
}

// Dispatch posts the pending news and the due daily jokes, unless it is quiet hours. A problem with
// one topic does not stop the others.
func (s *Service) Dispatch(ctx context.Context) error {
	cfg, err := loadSettings(ctx, s.settings)
	if err != nil {
		return err
	}
	if s.isQuiet(cfg) {
		return nil
	}

	var problems []error
	for _, topic := range Topics() {
		err = s.dispatchTopic(ctx, cfg, topic)
		if err != nil {
			problems = append(problems, fmt.Errorf("dispatch %s: %w", topic, err))
		}
	}

	return errors.Join(problems...) //nolint:wrapcheck // joins this function's own errors
}

func (s *Service) isQuiet(cfg settings) bool {
	return cfg.quietHours.contains(clockTimeOf(s.clock.Now().In(s.location)))
}

func (s *Service) dispatchTopic(ctx context.Context, cfg settings, topic Topic) error {
	subs, err := s.store.TopicSubscriptions(ctx, string(topic))
	if err != nil {
		return fmt.Errorf("load subscriptions: %w", err)
	}
	if len(subs) == 0 {
		return nil
	}

	isAvailable, err := s.isAvailable(ctx, topic)
	if err != nil || !isAvailable {
		return err
	}

	release, err := s.lockTopic(ctx, topic)
	if err != nil {
		return err
	}
	defer release()

	problems := []error{s.sendDailyJoke(ctx, cfg, topic, subs)}
	budget := dispatchBudget
	for _, sub := range subs {
		problems = append(problems, s.sendNews(ctx, cfg, sub, &budget))
	}

	return errors.Join(problems...) //nolint:wrapcheck // joins this function's own errors
}

// sendNews posts the pending items of one subscription until the day's maximum. The model is asked
// only about items the channel still has room for.
func (s *Service) sendNews(ctx context.Context, cfg settings, sub store.Subscription, budget *int) error {
	now := s.clock.Now().In(s.location)
	limit := cfg.newsLimit(Topic(sub.Topic))

	posted, err := s.store.PostedOn(ctx, sub.ChannelID, sub.Topic, now)
	if err != nil {
		return fmt.Errorf("send news: %w", err)
	}
	if posted >= limit {
		return nil
	}

	query := store.PendingQuery{
		Subscription: sub,
		Now:          now,
		TitleSince:   now.Add(-titleWindow),
		Limit:        pendingBatch,
	}
	// A video can take days to become a trend.
	if Topic(sub.Topic) != TopicViralVideos {
		query.PublishedSince = now.Add(-newsMaxAge)
	}

	items, err := s.store.Pending(ctx, query)
	if err != nil {
		return fmt.Errorf("send news: %w", err)
	}

	for _, item := range items {
		if posted >= limit {
			return nil
		}

		ready, state, prepareErr := s.prepare(ctx, cfg, item, budget)
		if prepareErr != nil {
			return prepareErr
		}
		if state != itemReady {
			continue
		}

		isSent, sendErr := s.deliver(ctx, cfg, sub, itemPost(ready, Locale(sub.Locale)), ready.TitleKey, limit)
		if sendErr != nil {
			return sendErr
		}
		if isSent {
			posted++
		}
	}

	return nil
}

// deliver claims post for the channel and sends it. It reports false when the channel already has
// it, is at its limit, or it is quiet hours. A failed send gives the claim back, so the post is
// tried again, except when the channel is undeliverable.
func (s *Service) deliver(
	ctx context.Context, cfg settings, sub store.Subscription, post Post, titleKey string, limit int,
) (bool, error) {
	// Quiet hours may have started since the dispatch did.
	if s.isQuiet(cfg) {
		return false, nil
	}

	now := s.clock.Now().In(s.location)
	claim := store.Delivery{
		ChannelID: sub.ChannelID,
		Key:       post.ID,
		Topic:     sub.Topic,
		TitleKey:  titleKey,
		Day:       now,
		IsJoke:    post.JokeKind != "",
		At:        now,
	}
	result, err := s.store.Claim(ctx, claim, limit, now.Add(-titleWindow))
	if err != nil {
		return false, fmt.Errorf("deliver post: %w", err)
	}
	if result != store.Claimed {
		return false, nil
	}

	err = s.sender.SendCopucha(ctx, sub.ChannelID, post)
	if errors.Is(err, ErrUndeliverable) {
		s.logger.WarnContext(ctx, "copuchento channel is undeliverable", "topic", sub.Topic, "error", err)

		return false, nil
	}
	if err != nil {
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		defer cancel()

		releaseErr := s.store.Release(releaseCtx, sub.ChannelID, post.ID)

		return false, fmt.Errorf("deliver post: %w", errors.Join(err, releaseErr))
	}

	return true, nil
}

func itemPost(item store.Item, locale Locale) Post {
	src, _ := findSource(item.SourceKey)

	return Post{
		ID:              item.Key,
		Topic:           Topic(item.Topic),
		Locale:          locale,
		Title:           item.Title,
		URL:             item.URL,
		Source:          src.name,
		PublishedAt:     item.PublishedAt,
		Store:           item.Store,
		OriginalPrice:   item.OriginalPrice,
		FinalPrice:      item.FinalPrice,
		DiscountPercent: item.DiscountPercent,
		EndsAt:          item.EndsAt,
		VideoChannel:    item.VideoChannel,
		Verdict:         Verdict(item.Verdict),
		Joke:            pickJoke(locale, item.JokeES, item.JokeEN),
	}
}

// Latest returns the latest posts for a member who asks, newest first: up to five of one topic, or
// one per topic. It requests the sources that are due first. Nothing it returns counts as posted.
func (s *Service) Latest(ctx context.Context, q LatestQuery) ([]Post, error) {
	locale, localeErr := ParseLocale(string(q.Locale))
	var topicErr error
	if q.Topic != "" {
		_, topicErr = ParseTopic(string(q.Topic))
	}
	err := errors.Join(
		validateSnowflake("guild_id", q.GuildID), validateSnowflake("channel_id", q.ChannelID), localeErr, topicErr)
	if err != nil {
		return nil, err //nolint:wrapcheck // joins this function's own errors
	}

	cfg, err := loadSettings(ctx, s.settings)
	if err != nil {
		return nil, err
	}

	topics, err := s.latestTopics(ctx, q)
	if err != nil {
		return nil, err
	}

	perTopic := 1
	if q.Topic != "" {
		perTopic = maxLatestPosts
	}

	found := make([][]Post, len(topics))
	group, groupCtx := errgroup.WithContext(ctx)
	for i, topic := range topics {
		group.Go(func() error {
			posts, latestErr := s.latestOfTopic(groupCtx, cfg, topic, locale, perTopic)
			found[i] = posts

			return latestErr
		})
	}
	err = group.Wait()
	if err != nil {
		return nil, fmt.Errorf("get latest posts: %w", err)
	}

	posts := slices.Concat(found...)
	slices.SortStableFunc(posts, func(a, b Post) int {
		return b.PublishedAt.Compare(a.PublishedAt)
	})
	if len(posts) > maxLatestPosts {
		posts = posts[:maxLatestPosts]
	}

	return posts, nil
}

func (s *Service) latestTopics(ctx context.Context, q LatestQuery) ([]Topic, error) {
	if q.Topic != "" {
		isAvailable, err := s.isAvailable(ctx, q.Topic)
		if err != nil {
			return nil, err
		}
		if !isAvailable {
			return nil, ErrTopicUnavailable
		}

		return []Topic{q.Topic}, nil
	}

	subs, err := s.store.GuildSubscriptions(ctx, q.GuildID)
	if err != nil {
		return nil, fmt.Errorf("get latest posts: %w", err)
	}

	var topics []Topic
	for _, sub := range subs {
		if sub.ChannelID == q.ChannelID {
			topics = append(topics, Topic(sub.Topic))
		}
	}
	if len(topics) == 0 {
		topics = Topics()
	}

	var available []Topic
	for _, topic := range topics {
		isAvailable, availableErr := s.isAvailable(ctx, topic)
		if availableErr != nil {
			return nil, availableErr
		}
		if isAvailable {
			available = append(available, topic)
		}
	}

	return available, nil
}

// latestOfTopic returns up to count posts of topic. When the time for the sources and the model
// runs out, it goes on with what is stored.
func (s *Service) latestOfTopic(
	ctx context.Context, cfg settings, topic Topic, locale Locale, count int,
) ([]Post, error) {
	slowCtx, cancel := context.WithTimeout(ctx, latestTimeout)
	defer cancel()

	budget := 0
	release, err := s.lockTopic(slowCtx, topic)
	if err == nil {
		defer release()
		s.syncTopic(slowCtx, cfg, topic)
		budget = latestBudget
	}

	items, err := s.store.Recent(ctx, string(topic), s.clock.Now(), latestCandidates)
	if err != nil {
		return nil, fmt.Errorf("get latest of topic: %w", err)
	}

	var posts []Post
	for _, item := range items {
		if len(posts) == count {
			break
		}

		ready, state, prepareErr := s.prepare(slowCtx, cfg, item, &budget)
		if prepareErr != nil && slowCtx.Err() == nil {
			return nil, prepareErr
		}

		canShow := state == itemReady || (state == itemWaiting && !topic.holdsUnclassified())
		if canShow {
			posts = append(posts, itemPost(ready, locale))
		}
	}

	return posts, nil
}

// Run syncs and dispatches now and then on every tick until ctx ends. Failures are logged and
// tried again on the next tick.
func (s *Service) Run(ctx context.Context) error {
	if ctx == nil {
		return &InputError{Field: "ctx", Reason: "is required"}
	}
	defer s.httpClient.CloseIdleConnections()

	ticker := time.NewTicker(s.tickInterval)
	defer ticker.Stop()

	for {
		err := errors.Join(s.Sync(ctx), s.Dispatch(ctx))
		if ctx.Err() != nil {
			return nil //nolint:nilerr // the end of ctx is the clean stop
		}
		if err != nil {
			s.logger.WarnContext(ctx, "copuchento cycle failed", "error", err)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
