package copuchentocmd_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/disgoorg/disgo/discord"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
	"github.com/codigos-cruzados/chatisimo/internal/discord/internal/copuchentocmd"
)

// Instants of the sample posts, 1793800800 and 1794153600 in Unix time.
var (
	published = time.Unix(1793800800, 0)
	ends      = time.Unix(1794153600, 0)
)

func TestRenderPost(t *testing.T) {
	const url = "https://example.com/a"

	for _, tc := range []struct {
		name string
		post copuchento.Post
		want string
	}{
		{
			"ai",
			copuchento.Post{
				Topic: copuchento.TopicAI, Title: "Sale un modelo", URL: url, Source: "Fuente de Ejemplo",
				PublishedAt: published, Verdict: copuchento.VerdictUpdateCV, Joke: "ya programa mejor",
			},
			"🤖 **IA** · Fuente de Ejemplo · <t:1793800800:R>\n**[Sale un modelo](https://example.com/a)**\n" +
				"**Pegómetro:** 🟡 Actualiza el CV — ya programa mejor",
		},
		{
			"ai in English without a joke",
			copuchento.Post{
				Topic: copuchento.TopicAI, Locale: copuchento.LocaleENUS, Title: "A model", URL: url, Source: "Sample",
				PublishedAt: published, Verdict: copuchento.VerdictGone,
			},
			"🤖 **AI** · Sample · <t:1793800800:R>\n**[A model](https://example.com/a)**\n**Job-o-meter:** 🔴 Our jobs are gone",
		},
		{
			"politics without a joke",
			copuchento.Post{Topic: copuchento.TopicPolitics, Title: "Votan", URL: url, Source: "Diario", PublishedAt: published},
			"🏛️ **Política Chile** · Diario · <t:1793800800:R>\n**[Votan](https://example.com/a)**",
		},
		{
			"free game",
			copuchento.Post{
				Topic: copuchento.TopicFreeGames, Title: "Juego", URL: url, Store: "Tienda", OriginalPrice: "$14.990",
				EndsAt: ends, Joke: "Gratis como el pebre",
			},
			"🎮 **Juegos gratis** · Tienda\n**[Juego](https://example.com/a)** · ~~$14.990~~ **Gratis** hasta <t:1794153600:F>\nGratis como el pebre",
		},
		{
			"free game without price or end",
			copuchento.Post{Topic: copuchento.TopicFreeGames, Title: "Juego", URL: url, Store: "Tienda"},
			"🎮 **Juegos gratis** · Tienda\n**[Juego](https://example.com/a)** · **Gratis**",
		},
		{
			"deal",
			copuchento.Post{
				Topic: copuchento.TopicDeals, Title: "Juego", URL: url, Store: "Steam", OriginalPrice: "$39.990",
				FinalPrice: "$7.998", DiscountPercent: 80,
			},
			"💸 **Ofertas** · Steam\n**[Juego](https://example.com/a)** · ~~$39.990~~ **$7.998** (-80%)",
		},
		{
			"video",
			copuchento.Post{Topic: copuchento.TopicViralVideos, Title: "Perro", URL: url, VideoChannel: "Canal", Joke: "Guau"},
			"📹 **Videos virales** · Canal\n**[Perro](https://example.com/a)**\nGuau",
		},
		{
			"daily joke",
			copuchento.Post{Topic: copuchento.TopicAgeOfEmpires, JokeKind: copuchento.JokeTip, Joke: "Haz una maravilla"},
			"🏰 **El Eich** · Consejo pésimo del día\nHaz una maravilla",
		},
		{
			"hostile text",
			copuchento.Post{
				Topic: copuchento.TopicGaming, Title: "x](https://evil.example.com) @everyone <@1>", Source: "**S**",
				URL: "https://example.com/a_(b)", PublishedAt: published, Joke: "<#1> @here",
			},
			"🕹️ **Gamer** · \\*\\*S\\*\\* · <t:1793800800:R>\n" +
				"**[x\\](https://evil.example.com) \\@everyone \\<\\@1\\>](https://example.com/a_%28b%29)**\n\\<\\#1\\> \\@here",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.post.Locale == "" {
				tc.post.Locale = copuchento.LocaleESCL
			}
			got := copuchentocmd.RenderPost(tc.post)
			if got != tc.want {
				t.Errorf("RenderPost =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestEveryTopicAndJokeKindHasTexts(t *testing.T) {
	kinds := []copuchento.JokeKind{
		copuchento.JokeTip, copuchento.JokeExcuse, copuchento.JokeCivilization, copuchento.JokeDictionary, copuchento.JokeMatchmaking,
	}
	verdicts := []copuchento.Verdict{copuchento.VerdictSafe, copuchento.VerdictUpdateCV, copuchento.VerdictGone}

	for _, locale := range []copuchento.Locale{copuchento.LocaleESCL, copuchento.LocaleENUS} {
		var posts []copuchento.Post
		for _, topic := range copuchento.Topics() {
			posts = append(posts, copuchento.Post{Topic: topic, URL: "https://example.com", Title: "x"})
		}
		for _, kind := range kinds {
			posts = append(posts, copuchento.Post{Topic: copuchento.TopicRocketLeague, JokeKind: kind, Joke: "x"})
		}
		for _, verdict := range verdicts {
			posts = append(posts, copuchento.Post{Topic: copuchento.TopicAI, Verdict: verdict})
		}
		for _, post := range posts {
			post.Locale = locale
			got := copuchentocmd.RenderPost(post)
			if strings.Contains(got, "topic.") || strings.Contains(got, "joke_kind.") || strings.Contains(got, "verdict.") ||
				strings.Contains(got, "%!") || strings.HasPrefix(got, "👀") {
				t.Errorf("%s: RenderPost(%+v) = %q, want its texts", locale, post, got)
			}
		}
	}
}

func TestConfigCommandNeedsManageGuild(t *testing.T) {
	cmd := copuchentocmd.ConfigCommand()
	permissions := cmd.DefaultMemberPermissions
	if permissions.Value == nil || *permissions.Value != discord.PermissionManageGuild {
		t.Errorf("DefaultMemberPermissions = %+v, want ManageGuild", permissions)
	}
	if len(cmd.Contexts) != 1 || cmd.Contexts[0] != discord.InteractionContextTypeGuild {
		t.Errorf("Contexts = %v, want only servers", cmd.Contexts)
	}
}

func TestTryMapError(t *testing.T) {
	for _, tc := range []struct {
		err     error
		outcome string
	}{
		{copuchentocmd.ErrGuildOnly, "rejected:guild_only"},
		{copuchentocmd.ErrInvalidChannel, "rejected:invalid_input"},
		{copuchento.ErrForbidden, "rejected:forbidden"},
		{copuchento.ErrTopicUnavailable, "rejected:topic_unavailable"},
		{copuchento.ErrNotSubscribed, "rejected:not_subscribed"},
		{&copuchento.InputError{Field: "topic", Reason: "is unknown"}, "rejected:invalid_input"},
	} {
		rejection, isMapped := copuchentocmd.TryMapError("req", fmt.Errorf("wrapped: %w", tc.err))
		if !isMapped || rejection.Outcome != tc.outcome || rejection.Text == "" || strings.HasPrefix(rejection.Text, "err.") {
			t.Errorf("TryMapError(%v) = %+v, %v, want %s", tc.err, rejection, isMapped, tc.outcome)
		}
	}

	_, isMapped := copuchentocmd.TryMapError("req", errors.New("something else"))
	if isMapped {
		t.Error("TryMapError mapped an unknown error")
	}
}

func FuzzParseOptions(f *testing.F) {
	const valid = `{"id":"1","name":"copucha-config","type":1,"options":[{"name":"subscribe","type":1,"options":[
		{"name":"channel","type":7,"value":"300000000000000001"},{"name":"topic","type":3,"value":"ia"},
		{"name":"locale","type":3,"value":"en-US"}]}],
		"resolved":{"channels":{"300000000000000001":{"id":"300000000000000001","name":"general","type":0}}}}`
	for _, seed := range []string{
		valid,
		strings.Replace(valid, `"type":0`, `"type":2`, 1),
		strings.Replace(valid, `"value":"ia"`, `"value":7`, 1),
		strings.Replace(valid, `"value":"ia"`, `"value":"farandula"`, 1),
		strings.Replace(valid, `"channels":{"300000000000000001"`, `"channels":{"300000000000000002"`, 1),
		`{"id":"1","name":"copucha","type":1}`,
	} {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, raw []byte) {
		var data discord.SlashCommandInteractionData
		if json.Unmarshal(raw, &data) != nil {
			return
		}

		options, err := copuchentocmd.ParseOptions(data)
		if err != nil {
			_, isMapped := copuchentocmd.TryMapError("req", err)
			if !isMapped {
				t.Errorf("ParseOptions error %v has no text", err)
			}
			return
		}
		if options.Topic != "" {
			_, err = copuchento.ParseTopic(string(options.Topic))
		}
		if err != nil || (options.Locale != "" && options.Locale != copuchento.LocaleESCL && options.Locale != copuchento.LocaleENUS) {
			t.Errorf("ParseOptions accepted %+v", options)
		}
		if options.ChannelID != "" && !strings.Contains(string(raw), options.ChannelID) {
			t.Errorf("ParseOptions invented the channel %q", options.ChannelID)
		}
	})
}

// The lengths are the most the feed parsers and the joke cleaner let through.
func TestTheLongestPostFitsInAMessage(t *testing.T) {
	got := copuchentocmd.RenderPost(copuchento.Post{
		Topic: copuchento.TopicFreeGames, Locale: copuchento.LocaleENUS, Title: strings.Repeat("*", 250),
		URL: "https://example.com/" + strings.Repeat("a", 680), Store: strings.Repeat("*", 100),
		OriginalPrice: strings.Repeat("9", 30), EndsAt: ends, Joke: strings.Repeat("*", 200),
	})
	if length := utf8.RuneCountInString(got); length > 2000 {
		t.Errorf("the longest post has %d characters, want at most 2000", length)
	}
}
