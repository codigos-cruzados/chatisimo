package copuchento_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
	"github.com/codigos-cruzados/chatisimo/internal/platform/config"
	"github.com/codigos-cruzados/chatisimo/internal/platform/llm"
	"github.com/codigos-cruzados/chatisimo/internal/platform/pgtest"
)

// Fixed fake snowflakes.
const (
	guildID      = "200000000000000001"
	otherGuildID = "200000000000000002"
	channelID    = "300000000000000001"
	otherChannel = "300000000000000002"
)

// Addresses of the sources the tests answer for. Every other source answers 404.
const (
	aiSource       = "openai.com/news/rss.xml"
	otherAISource  = "deepmind.google/blog/rss.xml"
	politicsSource = "www.ciperchile.cl/feed/"
	blunderSource  = "www.theclinic.cl/feed/"
	ageSource      = "www.ageofempires.com/feed/"
	steamAgeSource = "store.steampowered.com/feeds/news/app/813780/"
	gamerSource    = "www.pcgamer.com/rss/"
	epicSource     = "store-site-backend-static.ak.epicgames.com/freeGamesPromotions"
	dealSource     = "store.steampowered.com/api/featuredcategories"
	videoSource    = "www.googleapis.com/youtube/v3/videos"

	pollInterval = 30 * time.Minute
	testDeadline = 30 * time.Second
)

var (
	manager = copuchento.GuildScope{GuildID: guildID, CanManageGuild: true}
	member  = copuchento.GuildScope{GuildID: guildID}
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = t
}

type fakeSettings struct {
	mu     sync.Mutex
	values map[string]string
}

func (s *fakeSettings) Get(_ context.Context, name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	value, isSet := s.values[name]
	if !isSet {
		return "", config.ErrNotSet
	}

	return value, nil
}

func (s *fakeSettings) Secret(ctx context.Context, name string) (config.Secret, error) {
	value, err := s.Get(ctx, name)

	return config.NewSecret(value), err
}

func (s *fakeSettings) Set(name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.values[name] = value
}

// fakeWeb answers the requests to the sources without a network.
type fakeWeb struct {
	mu       sync.Mutex
	bodies   map[string]string
	requests []*http.Request
}

func (w *fakeWeb) RoundTrip(req *http.Request) (*http.Response, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.requests = append(w.requests, req)
	body, isKnown := w.bodies[req.URL.Host+req.URL.Path]
	status := http.StatusOK
	if !isKnown {
		status = http.StatusNotFound
	}

	return &http.Response{
		StatusCode: status,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func (w *fakeWeb) Serve(address, body string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.bodies[address] = body
}

func (w *fakeWeb) Fail(address string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	delete(w.bodies, address)
}

func (w *fakeWeb) Requests(address string) []*http.Request {
	w.mu.Lock()
	defer w.mu.Unlock()

	var found []*http.Request
	for _, req := range w.requests {
		if req.URL.Host+req.URL.Path == address {
			found = append(found, req)
		}
	}

	return found
}

type sentPost struct {
	channel string
	post    copuchento.Post
}

type fakeSender struct {
	mu   sync.Mutex
	sent []sentPost
	err  error
	// onSend runs once, at the next post.
	onSend func()
}

func (s *fakeSender) SendCopucha(_ context.Context, channel string, post copuchento.Post) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.err != nil {
		return s.err
	}
	s.sent = append(s.sent, sentPost{channel: channel, post: post})
	if s.onSend != nil {
		s.onSend()
		s.onSend = nil
	}

	return nil
}

func (s *fakeSender) OnSend(notify func()) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.onSend = notify
}

func (s *fakeSender) FailWith(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.err = err
}

// Take returns the posts sent since the last call.
func (s *fakeSender) Take() []sentPost {
	s.mu.Lock()
	defer s.mu.Unlock()

	sent := s.sent
	s.sent = nil

	return sent
}

// question is the JSON the module sends to the model, for an item or for a daily joke.
type question struct {
	Topic  string   `json:"topic"`
	Title  string   `json:"title"`
	Kind   string   `json:"kind"`
	Recent []string `json:"recent_jokes"`
}

// answer is the JSON the model gives back.
type answer struct {
	OnTopic bool   `json:"on_topic"`
	Tragedy bool   `json:"tragedy"`
	Verdict string `json:"verdict"`
	JokeES  string `json:"joke_es"`
	JokeEN  string `json:"joke_en"`
	ES      string `json:"es"`
	EN      string `json:"en"`
}

func plainAnswer() answer {
	return answer{
		OnTopic: true, Verdict: "update_cv", JokeES: "Chiste de prueba", JokeEN: "Sample joke",
		ES: "Chiste diario de prueba", EN: "Sample daily joke",
	}
}

type fakeModel struct {
	mu        sync.Mutex
	respond   func(q question) (string, error)
	questions []question
	requests  []llm.MediaRequest
}

func (m *fakeModel) GenerateWithMedia(_ context.Context, req llm.MediaRequest) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var q question
	err := json.Unmarshal([]byte(req.Text), &q)
	if err != nil {
		return "", fmt.Errorf("decode question: %w", err)
	}
	m.questions = append(m.questions, q)
	m.requests = append(m.requests, req)

	return m.respond(q)
}

// Answer makes the model answer what choose returns.
func (m *fakeModel) Answer(choose func(q question) answer) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.respond = func(q question) (string, error) {
		raw, err := json.Marshal(choose(q))

		return string(raw), err
	}
}

func (m *fakeModel) AnswerRaw(raw string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.respond = func(question) (string, error) { return raw, err }
}

func (m *fakeModel) Questions() []question {
	m.mu.Lock()
	defer m.mu.Unlock()

	return slices.Clone(m.questions)
}

func (m *fakeModel) Requests() []llm.MediaRequest {
	m.mu.Lock()
	defer m.mu.Unlock()

	return slices.Clone(m.requests)
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p) //nolint:wrapcheck // bytes.Buffer never fails
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

type harness struct {
	*copuchento.Service
	pool     *pgxpool.Pool
	clock    *fakeClock
	settings *fakeSettings
	web      *fakeWeb
	sender   *fakeSender
	model    *fakeModel
	logs     *syncBuffer
}

// newHarness builds a service over its own database, at noon of a Wednesday in Santiago.
func newHarness(t *testing.T) *harness {
	t.Helper()

	sources, err := migrationSources()
	if err != nil {
		t.Fatalf("migrationSources: %v", err)
	}
	database, err := pgtest.New(t.Context(), pgtest.Options{Sources: sources})
	if err != nil {
		t.Fatalf("pgtest.New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), testDeadline)
		defer cancel()

		closeErr := database.Close(ctx)
		if closeErr != nil {
			t.Errorf("close database: %v", closeErr)
		}
	})

	h := &harness{
		pool:     database.Pool(),
		clock:    &fakeClock{now: santiago(t, 4, 12, 0)},
		settings: &fakeSettings{values: map[string]string{}},
		web:      &fakeWeb{bodies: map[string]string{}},
		sender:   &fakeSender{},
		model:    &fakeModel{},
		logs:     &syncBuffer{},
	}
	h.model.Answer(func(question) answer { return plainAnswer() })
	h.restart(t)

	return h
}

// restart replaces the service with a new one over the same database, as a new process would.
func (h *harness) restart(t *testing.T) {
	t.Helper()

	svc, err := copuchento.New(copuchento.Deps{
		Pool:         h.pool,
		Settings:     h.settings,
		Clock:        h.clock,
		Sender:       h.sender,
		Model:        h.model,
		HTTPClient:   &http.Client{Transport: h.web},
		Logger:       slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		TickInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("copuchento.New: %v", err)
	}
	h.Service = svc
}

// santiago returns a time of a day of November 2026 in Santiago.
func santiago(t *testing.T, day, hour, minute int) time.Time {
	t.Helper()

	location, err := time.LoadLocation(copuchento.SantiagoTimezone)
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}

	return time.Date(2026, time.November, day, hour, minute, 0, 0, location)
}

func (h *harness) subscribe(t *testing.T, channel string, topic copuchento.Topic) {
	t.Helper()

	_, err := h.Subscribe(t.Context(), manager, copuchento.Subscription{ChannelID: channel, Topic: topic})
	if err != nil {
		t.Fatalf("Subscribe %s: %v", topic, err)
	}
}

// cycle does what a tick of Run does and returns what was posted.
func (h *harness) cycle(t *testing.T) []sentPost {
	t.Helper()

	err := errors.Join(h.Sync(t.Context()), h.Dispatch(t.Context()))
	if err != nil {
		t.Fatalf("cycle: %v", err)
	}

	return h.sender.Take()
}

// nextPoll advances the clock to the next poll and runs a cycle.
func (h *harness) nextPoll(t *testing.T) []sentPost {
	t.Helper()

	h.clock.Advance(pollInterval)

	return h.cycle(t)
}

type story struct {
	title string
	path  string
	at    time.Time
}

// news returns an RSS document with the stories, linked under example.com.
func news(stories ...story) string {
	var b strings.Builder
	b.WriteString(`<rss version="2.0"><channel><title>Example</title>`)
	for _, s := range stories {
		fmt.Fprintf(&b, "<item><title>%s</title><link>https://example.com/%s</link><pubDate>%s</pubDate></item>",
			html.EscapeString(s.title), s.path, s.at.Format(time.RFC1123Z))
	}
	b.WriteString("</channel></rss>")

	return b.String()
}

// stories returns count stories published now with distinct titles.
func (h *harness) stories(prefix string, count int) []story {
	out := make([]story, 0, count)
	for i := range count {
		name := fmt.Sprintf("%s-%d", prefix, i)
		out = append(out, story{title: "Noticia " + name, path: name, at: h.clock.Now()})
	}

	return out
}

func titles(posts []sentPost) []string {
	out := make([]string, 0, len(posts))
	for _, p := range posts {
		out = append(out, p.post.Title)
	}

	return out
}
