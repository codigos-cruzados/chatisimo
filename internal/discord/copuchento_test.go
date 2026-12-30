package discord_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
	"github.com/codigos-cruzados/chatisimo/internal/fakediscord"
	"github.com/codigos-cruzados/chatisimo/internal/platform/config"
)

// offlineFeeds answers one AI feed and 404 for every other source, without a network.
type offlineFeeds struct{}

func (offlineFeeds) RoundTrip(req *http.Request) (*http.Response, error) {
	status, body := http.StatusNotFound, ""
	if req.URL.Host == "openai.com" {
		status = http.StatusOK
		body = `<rss><channel><item><title>Sample @everyone model</title><link>https://example.com/model</link>` +
			`<pubDate>Sun, 01 Nov 2026 12:00:00 GMT</pubDate></item></channel></rss>`
	}

	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

// keylessSettings has every setting at its default and no app secret.
type keylessSettings struct{}

func (keylessSettings) Get(context.Context, string) (string, error) {
	return "", config.ErrNotSet
}

func (keylessSettings) Secret(context.Context, string) (config.Secret, error) {
	return config.Secret{}, config.ErrNotSet
}

// attachCopuchento gives the adapter a real service over fake feeds and without a model.
func attachCopuchento(t *testing.T, h *harness) *copuchento.Service {
	t.Helper()

	svc, err := copuchento.New(copuchento.Deps{
		Pool:       shared.Pool(),
		Settings:   keylessSettings{},
		Clock:      h.clock,
		Sender:     h.notifier,
		HTTPClient: &http.Client{Transport: offlineFeeds{}},
		Logger:     h.logger,
	})
	if err != nil {
		t.Fatalf("copuchento.New: %v", err)
	}
	h.adapter.SetCopuchento(svc)
	h.clock.Set(time.Date(2026, time.November, 1, 15, 0, 0, 0, time.UTC))

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), closeDeadline)
		defer cancel()

		scope := copuchento.GuildScope{GuildID: h.guild.ID, CanManageGuild: true}
		cleanErr := svc.Unsubscribe(ctx, scope, h.guild.ChannelID, "")
		if cleanErr != nil && !errors.Is(cleanErr, copuchento.ErrNotSubscribed) {
			t.Errorf("clean subscriptions: %v", cleanErr)
		}
	})

	return svc
}

func TestCopuchaConfigOverTheGateway(t *testing.T) {
	h := newHarness(t)
	attachCopuchento(t, h)
	mustSetUserLocale(t, h, userA, "es-419")
	mustSetUserLocale(t, h, userB, "en-US")
	mustSetGuildMemberPerms(t, h, h.guild, h.users[userA], "32")
	voice := h.fake.AddTypedChannel(h.guild, "General Voice", 2)

	forged := func(path string, options map[string]any) fakediscord.Slash {
		in := h.slashAt(path, true, options)
		in.BypassValidation = true
		return in
	}
	general := h.guild.ChannelID

	for _, step := range []struct {
		name string
		user string
		in   fakediscord.Slash
		want string
	}{
		{"a member cannot subscribe", userB, forged("/copucha-config/subscribe", map[string]any{"channel": general, "topic": "ia"}), "Manage Server"},
		{"a member cannot unsubscribe", userB, forged("/copucha-config/unsubscribe", map[string]any{"channel": general}), "Manage Server"},
		{"a member cannot list", userB, forged("/copucha-config/list", nil), "Manage Server"},
		{"nothing outside a server", userA, fakediscord.Slash{Path: "/copucha-config/list", BypassValidation: true}, "dentro de un servidor"},
		{"no news outside a server", userA, fakediscord.Slash{Path: "/copucha", BypassValidation: true}, "dentro de un servidor"},
		{"a voice channel", userA, forged("/copucha-config/subscribe", map[string]any{"channel": voice, "topic": "ia"}), "canal de texto"},
		{"an unknown topic", userA, forged("/copucha-config/subscribe", map[string]any{"channel": general, "topic": "farandula"}), "no son válidos"},
		{"no topic", userA, forged("/copucha-config/subscribe", map[string]any{"channel": general}), "no son válidos"},
		{"a topic without its key", userA, h.slashAt("/copucha-config/subscribe", true, map[string]any{"channel": general, "topic": "videos-virales"}), "no está disponible"},
		{"an empty list", userA, h.slashAt("/copucha-config/list", true, nil), "Ningún canal"},
		{
			"subscribe", userA, h.slashAt("/copucha-config/subscribe", true, map[string]any{"channel": general, "topic": "ia"}),
			"👀 Listo, <#" + general + "> queda suscrito a **IA**. Yo les cuento todo.",
		},
		{"subscribe in English", userA, h.slashAt("/copucha-config/subscribe", true, map[string]any{"channel": general, "topic": "gamer", "locale": "en-US"}), "**Gamer**"},
		{"list", userA, h.slashAt("/copucha-config/list", true, nil), "- <#" + general + ">: Gamer (en-US), IA"},
		{"unsubscribe", userA, h.slashAt("/copucha-config/unsubscribe", true, map[string]any{"channel": general, "topic": "gamer"}), "no cuento más de **Gamer** en <#" + general + ">"},
		{"unsubscribe again", userA, h.slashAt("/copucha-config/unsubscribe", true, map[string]any{"channel": general, "topic": "gamer"}), "no tiene esa suscripción"},
		{"unsubscribe all", userA, h.slashAt("/copucha-config/unsubscribe", true, map[string]any{"channel": general}), "no cuento nada más"},
	} {
		got := slashOrFail(t, h, step.user, step.in).Message
		if got == nil || got.EphemeralFor != step.user || !strings.Contains(got.Content, step.want) {
			t.Errorf("%s: reply = %+v, want ephemeral with %q", step.name, got, step.want)
		}
	}
	assertNoPings(t, h.fake)
}

func TestCopuchaRepliesWithTheLatestNews(t *testing.T) {
	h := newHarness(t)
	attachCopuchento(t, h)
	mustSetUserLocale(t, h, userB, "en-US")

	slashOrFail(t, h, userB, h.slashAt("/copucha", true, map[string]any{"topic": "ia"}))

	const want = "🤖 **AI** · OpenAI · <t:1793534400:R>\n**[Sample \\@everyone model](https://example.com/model)**"
	waitFor(t, "the latest news", func() bool {
		for _, m := range h.fake.Visible(h.users[userB], h.guild.ChannelID) {
			if m.EphemeralFor == userB && m.Content == want {
				return true
			}
		}
		return false
	})
	for _, m := range h.fake.Visible(h.users[userA], h.guild.ChannelID) {
		if strings.Contains(m.Content, "Sample") {
			t.Error("another member sees the reply")
		}
	}
}

func TestSendCopuchaPostsOnceAndPingsNobody(t *testing.T) {
	w := newWorld(t)
	post := copuchento.Post{
		ID: "synthetic-key", Topic: copuchento.TopicAI, Locale: copuchento.LocaleESCL, Title: "@everyone", URL: "https://example.com",
		Source: "Sample", PublishedAt: time.Unix(1793534400, 0),
	}

	mustFail(t, w, routeCreateMessage, http.StatusInternalServerError, 0)
	err := w.notifier.SendCopucha(t.Context(), w.guild.ChannelID, post)
	if err == nil || errors.Is(err, copuchento.ErrUndeliverable) {
		t.Fatalf("SendCopucha = %v, want an error to retry", err)
	}
	for range 2 {
		err = w.notifier.SendCopucha(t.Context(), w.guild.ChannelID, post)
		if err != nil {
			t.Fatalf("SendCopucha: %v", err)
		}
	}

	visible := w.fake.Visible(w.users[userA], w.guild.ChannelID)
	if len(visible) != 1 || !strings.Contains(visible[0].Content, "\\@everyone") {
		t.Errorf("channel shows %+v, want the post once", visible)
	}
	assertNoPings(t, w.fake)
}

func TestSendCopuchaTellsApartChannelsThatCannotReceive(t *testing.T) {
	post := copuchento.Post{ID: "k", Topic: copuchento.TopicAI, Locale: copuchento.LocaleESCL, Title: "x", URL: "https://example.com"}

	for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusBadRequest} {
		w := newWorld(t)
		mustFail(t, w, routeCreateMessage, status, 50001)
		err := w.notifier.SendCopucha(t.Context(), w.guild.ChannelID, post)
		if !errors.Is(err, copuchento.ErrUndeliverable) || snowflakePattern.MatchString(err.Error()) {
			t.Errorf("status %d: %v, want ErrUndeliverable without IDs", status, err)
		}
	}

	w := newWorld(t)
	for _, channel := range []string{"", "0", "channel-999999999999999999"} {
		err := w.notifier.SendCopucha(t.Context(), channel, post)
		if !errors.Is(err, copuchento.ErrUndeliverable) || snowflakePattern.MatchString(err.Error()) {
			t.Errorf("channel %q: %v, want ErrUndeliverable without IDs", channel, err)
		}
	}
	if len(w.fake.Outbound()) != 0 {
		t.Error("an invalid channel reached Discord")
	}
}
