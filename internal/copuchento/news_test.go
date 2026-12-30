package copuchento_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
)

func TestNothingIsRequestedOrPostedWithoutSubscriptions(t *testing.T) {
	h := newHarness(t)
	h.web.Serve(aiSource, news(h.stories("ia", 2)...))

	first, second := h.cycle(t), h.nextPoll(t)

	if len(first)+len(second) != 0 || len(h.web.Requests(aiSource)) != 0 {
		t.Errorf("posted %d, requested %d times, want nothing", len(first)+len(second), len(h.web.Requests(aiSource)))
	}
}

func TestNewsArePostedOnceAndBacklogNever(t *testing.T) {
	h := newHarness(t)
	backlog := h.stories("vieja", 3)
	h.web.Serve(aiSource, news(backlog...))
	h.subscribe(t, channelID, copuchento.TopicAI)

	if posted := h.cycle(t); len(posted) != 0 {
		t.Fatalf("first sync posted %v, want no backlog", titles(posted))
	}

	published := h.clock.Now().Add(10 * time.Minute)
	fresh := story{title: "Sale el modelo de ejemplo", path: "modelo", at: published}
	h.web.Serve(aiSource, news(append(backlog, fresh)...))
	posted := h.nextPoll(t)
	if len(posted) != 1 {
		t.Fatalf("posted %v, want the new story", titles(posted))
	}

	got := posted[0]
	got.post.ID, got.post.PublishedAt = "", got.post.PublishedAt.UTC()
	want := sentPost{channel: channelID, post: copuchento.Post{
		Topic: copuchento.TopicAI, Locale: copuchento.LocaleESCL, Title: fresh.title,
		URL: "https://example.com/modelo", Source: "OpenAI", PublishedAt: published.UTC().Truncate(time.Second),
		Verdict: copuchento.VerdictUpdateCV, Joke: "Chiste de prueba",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("post = %+v\nwant   %+v", got, want)
	}

	h.restart(t)
	if again := h.nextPoll(t); len(again) != 0 {
		t.Errorf("after a restart posted %v again", titles(again))
	}
}

func TestTheSameStoryFromTwoSourcesIsPostedOnce(t *testing.T) {
	h := newHarness(t)
	h.web.Serve(aiSource, news())
	h.web.Serve(otherAISource, news())
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.cycle(t)

	h.web.Serve(aiSource, news(story{title: "¡Llegó la IA número 5!", path: "a", at: h.clock.Now()}))
	h.web.Serve(otherAISource, news(story{title: "llego la ia numero 5", path: "b", at: h.clock.Now()}))

	if posted := h.nextPoll(t); len(posted) != 1 {
		t.Errorf("posted %v, want one", titles(posted))
	}
}

func TestOldNewsIsNotPosted(t *testing.T) {
	h := newHarness(t)
	h.web.Serve(aiSource, news())
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.cycle(t)

	h.web.Serve(aiSource, news(story{title: "Noticia republicada", path: "old", at: h.clock.Now().Add(-49 * time.Hour)}))
	if posted := h.nextPoll(t); len(posted) != 0 {
		t.Errorf("posted %v, want nothing", titles(posted))
	}
}

func TestChannelsGetTheirOwnTopicsAndLocaleAndShareOneAnswer(t *testing.T) {
	h := newHarness(t)
	h.web.Serve(aiSource, news())
	h.web.Serve(gamerSource, news())
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.subscribe(t, otherChannel, copuchento.TopicGaming)
	_, err := h.Subscribe(t.Context(), manager, copuchento.Subscription{
		ChannelID: otherChannel, Topic: copuchento.TopicAI, Locale: copuchento.LocaleENUS,
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	h.cycle(t)

	h.web.Serve(aiSource, news(h.stories("ia", 1)...))
	h.web.Serve(gamerSource, news(h.stories("juego", 1)...))
	jokes := map[string]string{}
	for _, p := range h.nextPoll(t) {
		jokes[p.channel+" "+string(p.post.Topic)] = p.post.Joke
	}

	want := map[string]string{
		channelID + " ia":       "Chiste de prueba",
		otherChannel + " ia":    "Sample joke",
		otherChannel + " gamer": "Chiste de prueba",
	}
	if !reflect.DeepEqual(jokes, want) {
		t.Errorf("posts = %v, want %v", jokes, want)
	}
	if asked := len(h.model.Questions()); asked != 2 {
		t.Errorf("asked the model %d times, want once per item", asked)
	}
}

func TestDailyMaximumPerTopicAndChannel(t *testing.T) {
	h := newHarness(t)
	h.settings.Set(copuchento.SettingDailyMax, "2")
	h.web.Serve(aiSource, news())
	h.web.Serve(gamerSource, news())
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.subscribe(t, channelID, copuchento.TopicGaming)
	h.cycle(t)

	h.web.Serve(aiSource, news(h.stories("ia", 4)...))
	h.web.Serve(gamerSource, news(h.stories("juego", 1)...))
	if posted := h.nextPoll(t); len(posted) != 3 {
		t.Fatalf("posted %v, want 2 of one topic and 1 of the other", titles(posted))
	}
	if posted := h.nextPoll(t); len(posted) != 0 {
		t.Errorf("posted %v over the maximum", titles(posted))
	}

	h.clock.Set(santiago(t, 5, 9, 0))
	if posted := h.cycle(t); len(posted) != 2 {
		t.Errorf("next day posted %v, want the 2 left", titles(posted))
	}
}

func TestConcurrentDispatchesKeepTheMaximumAndDoNotRepeat(t *testing.T) {
	h := newHarness(t)
	h.settings.Set(copuchento.SettingDailyMax, "3")
	h.web.Serve(aiSource, news())
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.cycle(t)
	h.web.Serve(aiSource, news(h.stories("ia", 6)...))
	h.clock.Advance(pollInterval)
	err := h.Sync(t.Context())
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}

	first := h.Service
	h.restart(t)
	var group sync.WaitGroup
	for _, svc := range []*copuchento.Service{first, h.Service, first, h.Service} {
		group.Go(func() {
			dispatchErr := svc.Dispatch(t.Context())
			if dispatchErr != nil {
				t.Errorf("Dispatch: %v", dispatchErr)
			}
		})
	}
	group.Wait()

	seen := map[string]bool{}
	posted := h.sender.Take()
	for _, p := range posted {
		seen[p.post.ID] = true
	}
	if len(posted) != 3 || len(seen) != 3 {
		t.Errorf("posted %v, want 3 different", titles(posted))
	}
}

func TestQuietHoursHoldNewsForTheMorning(t *testing.T) {
	h := newHarness(t)
	h.settings.Set(copuchento.SettingDailyMax, "2")
	h.web.Serve(aiSource, news())
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.clock.Set(santiago(t, 4, 22, 59))
	h.cycle(t)

	h.clock.Set(santiago(t, 4, 23, 30))
	h.web.Serve(aiSource, news(h.stories("noche", 4)...))
	if posted := h.cycle(t); len(posted) != 0 {
		t.Fatalf("posted %v at 23:30", titles(posted))
	}
	if asked := len(h.model.Questions()); asked != 0 {
		t.Errorf("asked the model %d times in quiet hours, want none", asked)
	}
	h.clock.Set(santiago(t, 5, 8, 59))
	if posted := h.cycle(t); len(posted) != 0 {
		t.Fatalf("posted %v at 08:59", titles(posted))
	}
	h.clock.Set(santiago(t, 5, 9, 0))
	if posted := h.cycle(t); len(posted) != 2 {
		t.Errorf("posted %v at 09:00, want the daily maximum of 2", titles(posted))
	}
}

func TestAFailedSourceDoesNotStopTheOthers(t *testing.T) {
	h := newHarness(t)
	h.web.Serve(aiSource, news())
	h.web.Serve(otherAISource, "<html>maintenance</html>")
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.cycle(t)

	h.web.Serve(aiSource, news(h.stories("ia", 1)...))
	if posted := h.nextPoll(t); len(posted) != 1 {
		t.Fatalf("posted %v, want the story of the working source", titles(posted))
	}

	h.web.Serve(otherAISource, news(h.stories("atrasada", 1)...))
	if posted := h.nextPoll(t); len(posted) != 0 {
		t.Errorf("the first good sync of a source posted its backlog: %v", titles(posted))
	}
}

func TestSourcesAreRequestedOncePerInterval(t *testing.T) {
	h := newHarness(t)
	h.web.Serve(aiSource, news())
	h.subscribe(t, channelID, copuchento.TopicAI)

	h.cycle(t)
	h.clock.Advance(pollInterval - time.Second)
	h.cycle(t)
	if got := len(h.web.Requests(aiSource)); got != 1 {
		t.Errorf("requested %d times before the interval, want 1", got)
	}
	h.clock.Advance(time.Second)
	h.cycle(t)
	if got := len(h.web.Requests(aiSource)); got != 2 {
		t.Errorf("requested %d times after the interval, want 2", got)
	}
}

func TestAFailingSourceIsNotRequestedBeforeTheInterval(t *testing.T) {
	h := newHarness(t)
	h.subscribe(t, channelID, copuchento.TopicAI)

	h.cycle(t)
	h.clock.Advance(time.Minute)
	h.cycle(t)
	if got := len(h.web.Requests(aiSource)); got != 1 {
		t.Errorf("requested a failing source %d times in a minute, want 1", got)
	}
}

func TestAFailedSendIsTriedAgain(t *testing.T) {
	h := newHarness(t)
	h.web.Serve(aiSource, news())
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.cycle(t)
	h.web.Serve(aiSource, news(h.stories("ia", 1)...))
	h.clock.Advance(pollInterval)

	h.sender.FailWith(errors.New("synthetic outage"))
	err := errors.Join(h.Sync(t.Context()), h.Dispatch(t.Context()))
	if err == nil {
		t.Error("Dispatch hid the failed send")
	}

	h.sender.FailWith(nil)
	if posted := h.cycle(t); len(posted) != 1 {
		t.Errorf("posted %v, want the story that failed", titles(posted))
	}
}

func TestAnUndeliverablePostIsNotTriedAgain(t *testing.T) {
	h := newHarness(t)
	h.web.Serve(aiSource, news())
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.cycle(t)
	h.web.Serve(aiSource, news(h.stories("ia", 1)...))

	h.sender.FailWith(fmt.Errorf("channel is gone: %w", copuchento.ErrUndeliverable))
	h.nextPoll(t)
	h.sender.FailWith(nil)
	if posted := h.cycle(t); len(posted) != 0 {
		t.Errorf("posted %v, want nothing", titles(posted))
	}
}

const epicOffer = `{"data":{"Catalog":{"searchStore":{"elements":[{"id":"a1","title":"Juego de Ejemplo","productSlug":"ejemplo",
"price":{"totalPrice":{"originalPrice":1499000,"fmtPrice":{"originalPrice":"CLP 14,990"}}},
"promotions":{"promotionalOffers":[{"promotionalOffers":[{"startDate":"2026-11-01T16:00:00.000Z","endDate":"2026-11-08T16:00:00.000Z","discountSetting":{"discountPercentage":0}}]}]}}]}}}}`

func TestFreeGamesAndDealsKeepTheirOwnTopic(t *testing.T) {
	h := newHarness(t)
	h.web.Serve(epicSource, `{"data":{"Catalog":{"searchStore":{"elements":[]}}}}`)
	h.web.Serve(dealSource, `{"specials":{"items":[]}}`)
	h.subscribe(t, channelID, copuchento.TopicFreeGames)
	h.subscribe(t, otherChannel, copuchento.TopicDeals)
	h.cycle(t)

	// The model says they are off topic, and a dedicated source wins.
	h.model.Answer(func(question) answer { return answer{JokeES: "Oferta", JokeEN: "Deal"} })
	h.web.Serve(epicSource, epicOffer)
	h.web.Serve(dealSource, `{"specials":{"items":[
		{"id":10,"type":0,"name":"Juego en Oferta","discount_percent":80,"original_price":3999000,"final_price":799800,"currency":"CLP"},
		{"id":11,"type":0,"name":"Poco Descuento","discount_percent":74,"original_price":3999000,"final_price":1039700,"currency":"CLP"},
		{"id":12,"type":0,"name":"Regalado","discount_percent":100,"original_price":3999000,"final_price":0,"currency":"CLP"}]}}`)
	posted := h.nextPoll(t)
	if len(posted) != 2 {
		t.Fatalf("posted %v, want the free game and the big deal", titles(posted))
	}

	free, deal := posted[0].post, posted[1].post
	isFreeRight := free.Topic == copuchento.TopicFreeGames && free.Store == "Epic Games Store" &&
		free.OriginalPrice == "CLP 14,990" && free.EndsAt.Equal(time.Date(2026, time.November, 8, 16, 0, 0, 0, time.UTC))
	if !isFreeRight {
		t.Errorf("free game = %+v", free)
	}
	isDealRight := deal.Topic == copuchento.TopicDeals && deal.Title == "Juego en Oferta" && deal.Store == "Steam" &&
		deal.OriginalPrice == "$39.990" && deal.FinalPrice == "$7.998" && deal.DiscountPercent == 80
	if !isDealRight {
		t.Errorf("deal = %+v", deal)
	}
}

const videoList = `{"items":[
{"id":"video-ok-01","snippet":{"title":"Perro de ejemplo","channelTitle":"Canal de Ejemplo","publishedAt":"2026-10-20T10:00:00Z"},"contentDetails":{"contentRating":{}}},
{"id":"video-18-01","snippet":{"title":"Solo adultos","channelTitle":"Otro","publishedAt":"2026-11-04T10:00:00Z"},"contentDetails":{"contentRating":{"ytRating":"ytAgeRestricted"}}}]}`

func TestViralVideosNeedTheirKeyAndLeaveOutAgeRestricted(t *testing.T) {
	h := newHarness(t)
	sub := copuchento.Subscription{ChannelID: channelID, Topic: copuchento.TopicViralVideos}

	_, err := h.Subscribe(t.Context(), manager, sub)
	if !errors.Is(err, copuchento.ErrTopicUnavailable) {
		t.Fatalf("Subscribe without a key = %v, want ErrTopicUnavailable", err)
	}
	_, err = h.Latest(t.Context(), copuchento.LatestQuery{GuildID: guildID, ChannelID: channelID, Topic: sub.Topic})
	if !errors.Is(err, copuchento.ErrTopicUnavailable) {
		t.Errorf("Latest without a key = %v, want ErrTopicUnavailable", err)
	}

	key := strings.Repeat("synthetic", 4)
	h.settings.Set(copuchento.SettingYouTubeAPIKey, key)
	h.web.Serve(videoSource, `{"items":[]}`)
	h.subscribe(t, channelID, copuchento.TopicViralVideos)
	h.cycle(t)
	h.web.Serve(videoSource, videoList)
	posted := h.nextPoll(t)
	if len(posted) != 1 || posted[0].post.VideoChannel != "Canal de Ejemplo" ||
		posted[0].post.URL != "https://www.youtube.com/watch?v=video-ok-01" {
		t.Errorf("posted %+v, want only the unrestricted video", posted)
	}

	for _, req := range h.web.Requests(videoSource) {
		if req.Header.Get("X-Goog-Api-Key") != key || strings.Contains(req.URL.String(), key) {
			t.Error("the key must travel only in its header")
		}
	}
	h.web.Fail(videoSource)
	h.nextPoll(t)
	if strings.Contains(h.logs.String(), key) || strings.Contains(h.logs.String(), channelID) {
		t.Error("the logs carry the key or a channel ID")
	}
}

func TestInvalidSettingsStopTheCycle(t *testing.T) {
	for name, value := range map[string]string{
		copuchento.SettingPollInterval:         "1m",
		copuchento.SettingDailyMax:             "0",
		copuchento.SettingQuietHours:           "23:00",
		copuchento.SettingAgeJokeTime:          "8pm",
		copuchento.SettingRocketLeagueJokeTime: "24:00",
		copuchento.SettingDealMinDiscount:      "100",
		copuchento.SettingJokePrompt:           " ",
	} {
		t.Run(name, func(t *testing.T) {
			settings := &fakeSettings{values: map[string]string{name: value}}
			err := copuchento.ValidateSettings(t.Context(), settings)
			if !errors.Is(err, copuchento.ErrInvalidInput) || !strings.Contains(err.Error(), name) {
				t.Errorf("ValidateSettings = %v, want ErrInvalidInput naming the setting", err)
			}
		})
	}

	err := copuchento.ValidateSettings(t.Context(), &fakeSettings{})
	if err != nil {
		t.Errorf("ValidateSettings of the defaults = %v", err)
	}
}

func TestRunPostsUntilItsContextEnds(t *testing.T) {
	h := newHarness(t)
	h.web.Serve(aiSource, news())
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.cycle(t)
	h.web.Serve(aiSource, news(h.stories("ia", 1)...))
	h.clock.Advance(pollInterval)

	ctx, cancel := context.WithTimeout(t.Context(), testDeadline)
	defer cancel()
	arrived := make(chan struct{})
	h.sender.OnSend(func() { close(arrived) })
	done := make(chan error, 1)
	go func() { done <- h.Run(ctx) }()

	select {
	case <-arrived:
	case <-ctx.Done():
		t.Fatal("Run posted nothing")
	}
	cancel()
	err := <-done
	if err != nil {
		t.Errorf("Run = %v, want a clean stop", err)
	}
}
