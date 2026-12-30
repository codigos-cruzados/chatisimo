-- +goose Up
CREATE SCHEMA IF NOT EXISTS copuchento;

CREATE TABLE copuchento.subscription (
    guild_id   TEXT        NOT NULL,
    channel_id TEXT        NOT NULL,
    topic      TEXT        NOT NULL,
    locale     TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (guild_id, channel_id, topic)
);

CREATE INDEX subscription_topic_idx ON copuchento.subscription (topic);

CREATE TABLE copuchento.source_state (
    source_key      TEXT        PRIMARY KEY,
    last_attempt_at TIMESTAMPTZ NOT NULL,
    last_success_at TIMESTAMPTZ,
    etag            TEXT        NOT NULL DEFAULT '',
    last_modified   TEXT        NOT NULL DEFAULT ''
);

-- prev_sync_at is the previous successful sync of the source when the item was first seen. It is
-- null for the items of the first sync, which are backlog for every subscription.
CREATE TABLE copuchento.item (
    topic            TEXT        NOT NULL,
    item_key         TEXT        NOT NULL,
    source_key       TEXT        NOT NULL,
    title            TEXT        NOT NULL,
    title_key        TEXT        NOT NULL,
    url              TEXT        NOT NULL,
    summary          TEXT        NOT NULL DEFAULT '',
    published_at     TIMESTAMPTZ,
    store            TEXT        NOT NULL DEFAULT '',
    original_price   TEXT        NOT NULL DEFAULT '',
    final_price      TEXT        NOT NULL DEFAULT '',
    discount_percent INTEGER     NOT NULL DEFAULT 0,
    ends_at          TIMESTAMPTZ,
    video_channel    TEXT        NOT NULL DEFAULT '',
    prev_sync_at     TIMESTAMPTZ,
    first_seen_at    TIMESTAMPTZ NOT NULL,
    last_seen_at     TIMESTAMPTZ NOT NULL,
    expires_at       TIMESTAMPTZ NOT NULL,
    classified_at    TIMESTAMPTZ,
    attempts         INTEGER     NOT NULL DEFAULT 0,
    postable         BOOLEAN     NOT NULL DEFAULT FALSE,
    verdict          TEXT        NOT NULL DEFAULT '',
    joke_es          TEXT        NOT NULL DEFAULT '',
    joke_en          TEXT        NOT NULL DEFAULT '',
    PRIMARY KEY (topic, item_key)
);

CREATE INDEX item_title_idx ON copuchento.item (topic, title_key);
CREATE INDEX item_first_seen_idx ON copuchento.item (topic, first_seen_at);
CREATE INDEX item_last_seen_idx ON copuchento.item (last_seen_at);

CREATE TABLE copuchento.delivery (
    channel_id   TEXT        NOT NULL,
    item_key     TEXT        NOT NULL,
    topic        TEXT        NOT NULL,
    title_key    TEXT        NOT NULL,
    local_day    DATE        NOT NULL,
    is_joke      BOOLEAN     NOT NULL,
    delivered_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (channel_id, item_key)
);

CREATE INDEX delivery_day_idx ON copuchento.delivery (channel_id, topic, local_day);
CREATE INDEX delivery_title_idx ON copuchento.delivery (channel_id, title_key);

CREATE TABLE copuchento.daily_joke (
    topic     TEXT NOT NULL,
    local_day DATE NOT NULL,
    kind      TEXT NOT NULL,
    text_es   TEXT NOT NULL,
    text_en   TEXT NOT NULL,
    PRIMARY KEY (topic, local_day)
);

-- +goose Down
DROP TABLE copuchento.daily_joke;
DROP TABLE copuchento.delivery;
DROP TABLE copuchento.item;
DROP TABLE copuchento.source_state;
DROP TABLE copuchento.subscription;
