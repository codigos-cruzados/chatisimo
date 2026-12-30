// Package store holds the schema, goose migrations and queries of the copuchento module:
// subscriptions, source state, items, deliveries and daily jokes.
package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrations returns the goose migration files of schema copuchento, rooted at the directory that
// holds them.
func Migrations() (fs.FS, error) {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("copuchento migrations: %w", err)
	}

	return sub, nil
}

// Store runs the queries of schema copuchento.
type Store struct {
	pool *pgxpool.Pool
}

// New constructs a Store backed by pool.
func New(pool *pgxpool.Pool) (*Store, error) {
	if pool == nil {
		return nil, errors.New("copuchento store: nil pool")
	}

	return &Store{pool: pool}, nil
}

// Subscription is one topic a channel receives.
type Subscription struct {
	GuildID   string
	ChannelID string
	Topic     string
	Locale    string
	CreatedAt time.Time
}

const subscriptionColumns = "guild_id, channel_id, topic, locale, created_at"

func scanSubscription(row pgx.CollectableRow) (Subscription, error) {
	var sub Subscription
	err := row.Scan(&sub.GuildID, &sub.ChannelID, &sub.Topic, &sub.Locale, &sub.CreatedAt)
	if err != nil {
		return Subscription{}, fmt.Errorf("scan subscription: %w", err)
	}

	return sub, nil
}

// PutSubscription stores sub. A subscription that already exists keeps its creation time, so it is
// not treated as new, and takes the locale of sub.
func (s *Store) PutSubscription(ctx context.Context, sub Subscription) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO copuchento.subscription (guild_id, channel_id, topic, locale, created_at)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (guild_id, channel_id, topic) DO UPDATE SET locale = EXCLUDED.locale`,
		sub.GuildID, sub.ChannelID, sub.Topic, sub.Locale, sub.CreatedAt.UTC())
	if err != nil {
		return fmt.Errorf("put subscription: %w", err)
	}

	return nil
}

// DeleteSubscriptions removes the subscription of the channel to topic, or all of them when topic
// is empty, and returns how many it removed.
func (s *Store) DeleteSubscriptions(ctx context.Context, guildID, channelID, topic string) (int, error) {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM copuchento.subscription
		 WHERE guild_id = $1 AND channel_id = $2 AND ($3 = '' OR topic = $3)`,
		guildID, channelID, topic)
	if err != nil {
		return 0, fmt.Errorf("delete subscriptions: %w", err)
	}

	return int(tag.RowsAffected()), nil
}

// GuildSubscriptions returns the subscriptions of a guild ordered by channel and topic.
func (s *Store) GuildSubscriptions(ctx context.Context, guildID string) ([]Subscription, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+subscriptionColumns+` FROM copuchento.subscription
		 WHERE guild_id = $1 ORDER BY channel_id, topic`, guildID)
	if err != nil {
		return nil, fmt.Errorf("list guild subscriptions: %w", err)
	}

	subs, err := pgx.CollectRows(rows, scanSubscription)
	if err != nil {
		return nil, fmt.Errorf("list guild subscriptions: %w", err)
	}

	return subs, nil
}

// TopicSubscriptions returns every subscription to topic, oldest first.
func (s *Store) TopicSubscriptions(ctx context.Context, topic string) ([]Subscription, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+subscriptionColumns+` FROM copuchento.subscription
		 WHERE topic = $1 ORDER BY created_at, guild_id, channel_id`, topic)
	if err != nil {
		return nil, fmt.Errorf("list topic subscriptions: %w", err)
	}

	subs, err := pgx.CollectRows(rows, scanSubscription)
	if err != nil {
		return nil, fmt.Errorf("list topic subscriptions: %w", err)
	}

	return subs, nil
}

// SubscribedTopics returns the topics at least one channel receives.
func (s *Store) SubscribedTopics(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT topic FROM copuchento.subscription ORDER BY topic`)
	if err != nil {
		return nil, fmt.Errorf("list subscribed topics: %w", err)
	}

	topics, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list subscribed topics: %w", err)
	}

	return topics, nil
}

// SourceState is what the last requests to a source left behind.
type SourceState struct {
	LastAttemptAt time.Time
	ETag          string
	LastModified  string
}

// GetSourceState returns the state of a source, zero when it was never requested.
func (s *Store) GetSourceState(ctx context.Context, sourceKey string) (SourceState, error) {
	var state SourceState
	err := s.pool.QueryRow(ctx,
		`SELECT last_attempt_at, etag, last_modified FROM copuchento.source_state WHERE source_key = $1`,
		sourceKey).Scan(&state.LastAttemptAt, &state.ETag, &state.LastModified)
	if errors.Is(err, pgx.ErrNoRows) {
		return SourceState{}, nil
	}
	if err != nil {
		return SourceState{}, fmt.Errorf("get source state: %w", err)
	}

	return state, nil
}

// MarkAttempt records that the source is being requested at now.
func (s *Store) MarkAttempt(ctx context.Context, sourceKey string, now time.Time) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO copuchento.source_state (source_key, last_attempt_at) VALUES ($1, $2)
		 ON CONFLICT (source_key) DO UPDATE SET last_attempt_at = EXCLUDED.last_attempt_at`,
		sourceKey, now.UTC())
	if err != nil {
		return fmt.Errorf("mark source attempt: %w", err)
	}

	return nil
}

// Item is one piece of news, offer or video of a topic.
type Item struct {
	Topic           string
	Key             string
	SourceKey       string
	Title           string
	TitleKey        string
	URL             string
	Summary         string
	PublishedAt     time.Time
	Store           string
	OriginalPrice   string
	FinalPrice      string
	DiscountPercent int
	EndsAt          time.Time
	VideoChannel    string
	FirstSeenAt     time.Time
	ExpiresAt       time.Time

	Classified bool
	Attempts   int
	Postable   bool
	Verdict    string
	JokeES     string
	JokeEN     string
}

// Sync is the outcome of one successful request to a source.
type Sync struct {
	SourceKey    string
	Topic        string
	Items        []Item
	ETag         string
	LastModified string
	Now          time.Time
	// TitleWindow is how long after an item was last seen another one with the same title is a
	// repeat of it.
	TitleWindow time.Duration
}

// SaveSync stores the new items of a sync and the state of its source in one transaction. An item
// already known, by key or by a recent title, only has its last sighting updated.
func (s *Store) SaveSync(ctx context.Context, sync Sync) (int, error) {
	inserted := 0
	now := sync.Now.UTC()

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The topic lock keeps two sources of a topic from storing the same story at once.
		_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('copuchento.topic:' || $1, 0))`, sync.Topic)
		if err != nil {
			return fmt.Errorf("lock topic: %w", err)
		}

		var previous pgtype.Timestamptz
		err = tx.QueryRow(ctx,
			`SELECT last_success_at FROM copuchento.source_state WHERE source_key = $1`,
			sync.SourceKey).Scan(&previous)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read source state: %w", err)
		}

		for _, item := range sync.Items {
			isNew, saveErr := saveItem(ctx, tx, item, previous, now, now.Add(-sync.TitleWindow))
			if saveErr != nil {
				return saveErr
			}
			if isNew {
				inserted++
			}
		}

		_, err = tx.Exec(ctx,
			`INSERT INTO copuchento.source_state (source_key, last_attempt_at, last_success_at, etag, last_modified)
			 VALUES ($1, $2, $2, $3, $4)
			 ON CONFLICT (source_key) DO UPDATE SET
			     last_success_at = EXCLUDED.last_success_at,
			     etag = EXCLUDED.etag,
			     last_modified = EXCLUDED.last_modified`,
			sync.SourceKey, now, sync.ETag, sync.LastModified)
		if err != nil {
			return fmt.Errorf("save source state: %w", err)
		}

		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("save sync: %w", err)
	}

	return inserted, nil
}

func saveItem(
	ctx context.Context, tx pgx.Tx, item Item, previous pgtype.Timestamptz, now, titleSince time.Time,
) (bool, error) {
	touched, err := tx.Exec(ctx,
		`UPDATE copuchento.item SET last_seen_at = $4
		 WHERE topic = $1 AND (item_key = $2 OR (title_key = $3 AND last_seen_at > $5))`,
		item.Topic, item.Key, item.TitleKey, now, titleSince)
	if err != nil {
		return false, fmt.Errorf("touch item: %w", err)
	}
	if touched.RowsAffected() > 0 {
		return false, nil
	}

	_, err = tx.Exec(ctx,
		`INSERT INTO copuchento.item (
		     topic, item_key, source_key, title, title_key, url, summary, published_at, store,
		     original_price, final_price, discount_percent, ends_at, video_channel, prev_sync_at,
		     first_seen_at, last_seen_at, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $16, $17)`,
		item.Topic, item.Key, item.SourceKey, item.Title, item.TitleKey, item.URL, item.Summary,
		nullTime(item.PublishedAt), item.Store, item.OriginalPrice, item.FinalPrice, item.DiscountPercent,
		nullTime(item.EndsAt), item.VideoChannel, previous, now, item.ExpiresAt.UTC())
	if err != nil {
		return false, fmt.Errorf("insert item: %w", err)
	}

	return true, nil
}

func nullTime(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t.UTC(), Valid: !t.IsZero()}
}

// PurgeItems deletes the items no source has listed since before. An item still listed is kept,
// however old, so it is never taken for a new one.
func (s *Store) PurgeItems(ctx context.Context, before time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM copuchento.item WHERE last_seen_at < $1`, before.UTC())
	if err != nil {
		return fmt.Errorf("purge items: %w", err)
	}

	return nil
}

const itemColumns = `i.topic, i.item_key, i.source_key, i.title, i.title_key, i.url, i.summary,
	i.published_at, i.store, i.original_price, i.final_price, i.discount_percent, i.ends_at,
	i.video_channel, i.first_seen_at, i.expires_at, i.classified_at IS NOT NULL, i.attempts,
	i.postable, i.verdict, i.joke_es, i.joke_en`

func scanItem(row pgx.CollectableRow) (Item, error) {
	var item Item
	var publishedAt, endsAt pgtype.Timestamptz
	err := row.Scan(&item.Topic, &item.Key, &item.SourceKey, &item.Title, &item.TitleKey, &item.URL,
		&item.Summary, &publishedAt, &item.Store, &item.OriginalPrice, &item.FinalPrice,
		&item.DiscountPercent, &endsAt, &item.VideoChannel, &item.FirstSeenAt, &item.ExpiresAt,
		&item.Classified, &item.Attempts, &item.Postable, &item.Verdict, &item.JokeES, &item.JokeEN)
	if err != nil {
		return Item{}, fmt.Errorf("scan item: %w", err)
	}

	item.PublishedAt = publishedAt.Time
	item.EndsAt = endsAt.Time

	return item, nil
}

// PendingQuery selects the items a subscription is still owed.
type PendingQuery struct {
	Subscription Subscription
	Now          time.Time
	// PublishedSince leaves out older news. Zero means any age.
	PublishedSince time.Time
	// TitleSince is the start of the window in which an equal title in the channel is a repeat.
	TitleSince time.Time
	Limit      int
}

// Pending returns the items to post for a subscription, newest first. An item counts only when its
// source had already been synced after the subscription was created, so backlog never does.
func (s *Store) Pending(ctx context.Context, q PendingQuery) ([]Item, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+itemColumns+` FROM copuchento.item i
		 WHERE i.topic = $1
		   AND i.prev_sync_at >= $2
		   AND i.expires_at > $3
		   AND ($4::timestamptz IS NULL OR i.published_at IS NULL OR i.published_at > $4)
		   AND (i.classified_at IS NULL OR i.postable)
		   AND NOT EXISTS (
		       SELECT 1 FROM copuchento.delivery d
		       WHERE d.channel_id = $5
		         AND (d.item_key = i.item_key OR (d.title_key = i.title_key AND d.delivered_at > $6)))
		 ORDER BY COALESCE(i.published_at, i.first_seen_at) DESC, i.item_key
		 LIMIT $7`,
		q.Subscription.Topic, q.Subscription.CreatedAt.UTC(), q.Now.UTC(), nullTime(q.PublishedSince),
		q.Subscription.ChannelID, q.TitleSince.UTC(), q.Limit)
	if err != nil {
		return nil, fmt.Errorf("list pending items: %w", err)
	}

	items, err := pgx.CollectRows(rows, scanItem)
	if err != nil {
		return nil, fmt.Errorf("list pending items: %w", err)
	}

	return items, nil
}

// Recent returns the newest items of a topic whose offer, if any, is still open at now.
func (s *Store) Recent(ctx context.Context, topic string, now time.Time, limit int) ([]Item, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+itemColumns+` FROM copuchento.item i
		 WHERE i.topic = $1
		   AND (i.ends_at IS NULL OR i.ends_at > $2)
		   AND (i.classified_at IS NULL OR i.postable)
		 ORDER BY COALESCE(i.published_at, i.first_seen_at) DESC, i.item_key
		 LIMIT $3`,
		topic, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("list recent items: %w", err)
	}

	items, err := pgx.CollectRows(rows, scanItem)
	if err != nil {
		return nil, fmt.Errorf("list recent items: %w", err)
	}

	return items, nil
}

// SaveClassification stores what the model said about item, for every channel to share.
func (s *Store) SaveClassification(ctx context.Context, item Item, now time.Time) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE copuchento.item
		 SET classified_at = $3, postable = $4, verdict = $5, joke_es = $6, joke_en = $7
		 WHERE topic = $1 AND item_key = $2`,
		item.Topic, item.Key, now.UTC(), item.Postable, item.Verdict, item.JokeES, item.JokeEN)
	if err != nil {
		return fmt.Errorf("save classification: %w", err)
	}

	return nil
}

// AddAttempt counts one unusable answer of the model about item.
func (s *Store) AddAttempt(ctx context.Context, item Item) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE copuchento.item SET attempts = attempts + 1 WHERE topic = $1 AND item_key = $2`,
		item.Topic, item.Key)
	if err != nil {
		return fmt.Errorf("count classification attempt: %w", err)
	}

	return nil
}

// Delivery is one post in a channel.
type Delivery struct {
	ChannelID string
	Key       string
	Topic     string
	TitleKey  string
	Day       time.Time
	IsJoke    bool
	At        time.Time
}

// ClaimResult tells what Claim decided.
type ClaimResult int

const (
	// Claimed means the caller must send the post.
	Claimed ClaimResult = iota
	// AlreadyDelivered means the channel already got the post.
	AlreadyDelivered
	// LimitReached means the channel already got the day's maximum of the topic.
	LimitReached
)

// Claim reserves a post for a channel before it is sent. It counts the news of the topic already
// posted that day against limit; a daily joke is not counted. Claims of one channel run one at a
// time, so concurrent callers cannot pass the limit or repeat a post.
func (s *Store) Claim(ctx context.Context, d Delivery, limit int, titleSince time.Time) (ClaimResult, error) {
	result := Claimed

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			`SELECT pg_advisory_xact_lock(hashtextextended('copuchento.channel:' || $1, 0))`, d.ChannelID)
		if err != nil {
			return fmt.Errorf("lock channel: %w", err)
		}

		var isRepeat bool
		var posted int
		err = tx.QueryRow(ctx,
			`SELECT
			     EXISTS (SELECT 1 FROM copuchento.delivery
			             WHERE channel_id = $1
			               AND (item_key = $2 OR (title_key = $3 AND delivered_at > $4))),
			     (SELECT count(*) FROM copuchento.delivery
			      WHERE channel_id = $1 AND topic = $5 AND local_day = $6 AND NOT is_joke)`,
			d.ChannelID, d.Key, d.TitleKey, titleSince.UTC(), d.Topic, dateOf(d.Day)).Scan(&isRepeat, &posted)
		if err != nil {
			return fmt.Errorf("check delivery: %w", err)
		}
		if isRepeat {
			result = AlreadyDelivered

			return nil
		}
		if !d.IsJoke && posted >= limit {
			result = LimitReached

			return nil
		}

		_, err = tx.Exec(ctx,
			`INSERT INTO copuchento.delivery (channel_id, item_key, topic, title_key, local_day, is_joke, delivered_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			d.ChannelID, d.Key, d.Topic, d.TitleKey, dateOf(d.Day), d.IsJoke, d.At.UTC())
		if err != nil {
			return fmt.Errorf("insert delivery: %w", err)
		}

		return nil
	})
	if err != nil {
		return AlreadyDelivered, fmt.Errorf("claim delivery: %w", err)
	}

	return result, nil
}

// Release undoes a claim whose post was not sent.
func (s *Store) Release(ctx context.Context, channelID, key string) error {
	_, err := s.pool.Exec(ctx,
		`DELETE FROM copuchento.delivery WHERE channel_id = $1 AND item_key = $2`, channelID, key)
	if err != nil {
		return fmt.Errorf("release delivery: %w", err)
	}

	return nil
}

// PostedOn returns how many news of the topic the channel got on day.
func (s *Store) PostedOn(ctx context.Context, channelID, topic string, day time.Time) (int, error) {
	var posted int
	err := s.pool.QueryRow(ctx,
		`SELECT count(*) FROM copuchento.delivery
		 WHERE channel_id = $1 AND topic = $2 AND local_day = $3 AND NOT is_joke`,
		channelID, topic, dateOf(day)).Scan(&posted)
	if err != nil {
		return 0, fmt.Errorf("count deliveries: %w", err)
	}

	return posted, nil
}

// HasDelivery reports whether the channel already got the post called key.
func (s *Store) HasDelivery(ctx context.Context, channelID, key string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM copuchento.delivery WHERE channel_id = $1 AND item_key = $2)`,
		channelID, key).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("find delivery: %w", err)
	}

	return exists, nil
}

// dateOf returns the calendar date of day in its own location.
func dateOf(day time.Time) pgtype.Date {
	year, month, dayOfMonth := day.Date()

	return pgtype.Date{Time: time.Date(year, month, dayOfMonth, 0, 0, 0, 0, time.UTC), Valid: true}
}

// Joke is the daily joke of a game topic.
type Joke struct {
	Topic  string
	Day    time.Time
	Kind   string
	TextES string
	TextEN string
}

// RecentJokes returns the last jokes of a topic, newest first.
func (s *Store) RecentJokes(ctx context.Context, topic string, limit int) ([]Joke, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT topic, local_day, kind, text_es, text_en FROM copuchento.daily_joke
		 WHERE topic = $1 ORDER BY local_day DESC LIMIT $2`, topic, limit)
	if err != nil {
		return nil, fmt.Errorf("list recent jokes: %w", err)
	}

	jokes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Joke, error) {
		var joke Joke
		scanErr := row.Scan(&joke.Topic, &joke.Day, &joke.Kind, &joke.TextES, &joke.TextEN)

		return joke, scanErr //nolint:wrapcheck // the caller adds the context
	})
	if err != nil {
		return nil, fmt.Errorf("list recent jokes: %w", err)
	}

	return jokes, nil
}

// PutJoke stores the joke of a day unless the day already has one, and returns the stored one.
func (s *Store) PutJoke(ctx context.Context, joke Joke) (Joke, error) {
	stored := Joke{Topic: joke.Topic, Day: joke.Day}
	err := s.pool.QueryRow(ctx,
		`INSERT INTO copuchento.daily_joke (topic, local_day, kind, text_es, text_en)
		 VALUES ($1, $2, $3, $4, $5)
		 ON CONFLICT (topic, local_day) DO UPDATE SET topic = EXCLUDED.topic
		 RETURNING kind, text_es, text_en`,
		joke.Topic, dateOf(joke.Day), joke.Kind, joke.TextES, joke.TextEN).
		Scan(&stored.Kind, &stored.TextES, &stored.TextEN)
	if err != nil {
		return Joke{}, fmt.Errorf("put joke: %w", err)
	}

	return stored, nil
}
