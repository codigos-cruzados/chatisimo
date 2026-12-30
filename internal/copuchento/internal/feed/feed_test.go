package feed_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento/internal/feed"
)

var now = time.Date(2026, time.November, 4, 15, 0, 0, 0, time.UTC)

const rssDocument = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:media="http://search.yahoo.com/mrss/" xmlns:atom="http://www.w3.org/2005/Atom"><channel>
<title>Example Daily</title>
<item><title>Old story</title><link>https://news.example.com/old</link><pubDate>Mon, 02 Nov 2026 10:00:00 +0000</pubDate></item>
<item><media:title>Not the title</media:title><title><![CDATA[New &amp; <b>shiny</b> model]]></title>
<atom:link rel="self" href="https://news.example.com/self"/>
<link>https://News.example.com/new?utm_source=rss&amp;id=7#top</link>
<description>&lt;p&gt;A &amp;#8217;quoted&amp;#8217; summary&lt;/p&gt;</description>
<pubDate>Wed, 04 Nov 2026 11:00:00 -0300</pubDate></item>
<item><title>No date</title><link>https://news.example.com/undated</link></item>
<item><title>Bad link</title><link>javascript:alert(1)</link><pubDate>Wed, 04 Nov 2026 11:00:00 GMT</pubDate></item>
<item><title></title><link>https://news.example.com/untitled</link><pubDate>Wed, 04 Nov 2026 11:00:00 GMT</pubDate></item>
</channel></rss>`

const atomDocument = `<feed xmlns="http://www.w3.org/2005/Atom"><title>Example</title>
<entry><title type="html">Future story</title><link rel="replies" href="https://news.example.com/comments"/>
<link rel="alternate" href="https://news.example.com/future"/><summary>Short</summary>
<published>2026-12-01T00:00:00Z</published><updated>2026-12-02T00:00:00Z</updated></entry></feed>`

func TestParseNewsReadsRSSNewestFirstAndDropsIncompleteEntries(t *testing.T) {
	items, err := feed.ParseNews([]byte(rssDocument), now)
	if err != nil {
		t.Fatalf("ParseNews: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %+v, want the 2 complete entries", items)
	}

	got := items[0]
	if got.Title != "New & shiny model" || got.URL != "https://news.example.com/new?id=7" {
		t.Errorf("first item = %q %q, want the clean title and canonical link", got.Title, got.URL)
	}
	if got.Summary != "A \u2019quoted\u2019 summary" {
		t.Errorf("summary = %q", got.Summary)
	}
	if want := time.Date(2026, time.November, 4, 14, 0, 0, 0, time.UTC); !got.PublishedAt.Equal(want) {
		t.Errorf("published at %v, want %v", got.PublishedAt, want)
	}
}

func TestParseNewsReadsAtomAndClampsFutureDates(t *testing.T) {
	items, err := feed.ParseNews([]byte(atomDocument), now)
	if err != nil {
		t.Fatalf("ParseNews: %v", err)
	}
	if len(items) != 1 || items[0].URL != "https://news.example.com/future" || !items[0].PublishedAt.Equal(now) {
		t.Errorf("items = %+v, want the alternate link dated now", items)
	}
}

func TestParseNewsRejectsOtherDocuments(t *testing.T) {
	for name, raw := range map[string]string{
		"empty":     "",
		"html page": "<html><body>Maintenance</body></html>",
		"json":      `{"items":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := feed.ParseNews([]byte(raw), now)
			if err == nil {
				t.Error("ParseNews succeeded, want an error")
			}
		})
	}
}

func TestParseEpicKeepsOnlyGamesFreeNow(t *testing.T) {
	const document = `{"data":{"Catalog":{"searchStore":{"elements":[
	{"id":"a1","title":"Free Now","productSlug":"free-now","price":{"totalPrice":{"originalPrice":1499000,"fmtPrice":{"originalPrice":"CLP 14,990"}}},
	 "promotions":{"promotionalOffers":[{"promotionalOffers":[{"startDate":"2026-11-01T16:00:00.000Z","endDate":"2026-11-08T16:00:00.000Z","discountSetting":{"discountPercentage":0}}]}],"upcomingPromotionalOffers":[]}},
	{"id":"a2","title":"Free Later","productSlug":"free-later","promotions":{"promotionalOffers":[],"upcomingPromotionalOffers":[{"promotionalOffers":[{"startDate":"2026-11-08T16:00:00.000Z","endDate":"2026-11-15T16:00:00.000Z","discountSetting":{"discountPercentage":0}}]}]}},
	{"id":"a3","title":"Only Cheaper","promotions":{"promotionalOffers":[{"promotionalOffers":[{"startDate":"2026-11-01T16:00:00.000Z","endDate":"2026-11-08T16:00:00.000Z","discountSetting":{"discountPercentage":50}}]}]}},
	{"id":"a4","title":"No Promotion","promotions":null},
	{"id":"a5","title":"Bad Slug","productSlug":"[]","promotions":{"promotionalOffers":[{"promotionalOffers":[{"startDate":"2026-11-01T16:00:00.000Z","endDate":"2026-11-05T16:00:00.000Z","discountSetting":{"discountPercentage":0}}]}]}}
	]}}}}`

	items, err := feed.ParseEpic([]byte(document), now)
	if err != nil {
		t.Fatalf("ParseEpic: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %+v, want the 2 games free now", items)
	}
	if items[0].URL != "https://store.epicgames.com/es-MX/p/free-now" || items[0].OriginalPrice != "CLP 14,990" {
		t.Errorf("first = %+v, want its page and price", items[0])
	}
	if !items[0].EndsAt.Equal(time.Date(2026, time.November, 8, 16, 0, 0, 0, time.UTC)) {
		t.Errorf("ends at %v", items[0].EndsAt)
	}
	if items[1].URL != "https://store.epicgames.com/es-MX/free-games" || items[1].OriginalPrice != "" {
		t.Errorf("second = %+v, want the free games page and no price", items[1])
	}
}

func TestParseGiveawaysKeepsOpenLimitedOffers(t *testing.T) {
	const document = `[
	{"id":1,"title":"Sample Quest (GOG) Giveaway","worth":"$19.99","gamerpower_url":"https://www.gamerpower.com/sample-quest","platforms":"PC, GOG","end_date":"2026-11-06 23:59:00","status":"Active"},
	{"id":2,"title":"Sample Realms (Steam) Key Giveaway","worth":"N/A","gamerpower_url":"https://www.gamerpower.com/realms","platforms":"PC, Steam","end_date":"2026-11-06 23:59:00","status":"Active"},
	{"id":3,"title":"Endless (Itch.io) Giveaway","worth":"$1.00","gamerpower_url":"https://www.gamerpower.com/endless","platforms":"PC","end_date":"N/A","status":"Active"},
	{"id":4,"title":"Over (Itch.io) Giveaway","worth":"$1.00","gamerpower_url":"https://www.gamerpower.com/over","platforms":"PC","end_date":"2026-11-04 14:59:00","status":"Active"},
	{"id":5,"title":"Expired (Itch.io) Giveaway","worth":"$1.00","gamerpower_url":"https://www.gamerpower.com/expired","platforms":"PC","end_date":"2026-11-06 23:59:00","status":"Expired"}]`

	items, err := feed.ParseGiveaways([]byte(document), now)
	if err != nil {
		t.Fatalf("ParseGiveaways: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %+v, want the 2 open limited offers", items)
	}
	if items[0].Title != "Sample Quest" || items[0].Store != "GOG" || items[0].OriginalPrice != "US$19.99" {
		t.Errorf("first = %+v", items[0])
	}
	if items[1].Title != "Sample Realms" || items[1].Store != "Steam" || items[1].OriginalPrice != "" {
		t.Errorf("second = %+v", items[1])
	}
}

func TestParseSteamDealsAppliesTheMinimumAndLeavesOutFreeGames(t *testing.T) {
	const document = `{"specials":{"items":[
	{"id":10,"type":0,"name":"At The Minimum","discount_percent":75,"original_price":3999000,"final_price":999700,"currency":"CLP","discount_expiration":1793900000},
	{"id":11,"type":0,"name":"One Below","discount_percent":74,"original_price":3999000,"final_price":1039700,"currency":"CLP"},
	{"id":12,"type":0,"name":"Free","discount_percent":100,"original_price":3999000,"final_price":0,"currency":"CLP"},
	{"id":13,"type":2,"name":"Bundle","discount_percent":90,"original_price":3999000,"final_price":399900,"currency":"CLP"},
	{"id":14,"type":0,"name":"Dollars","discount_percent":90,"original_price":3999,"final_price":399,"currency":"USD"},
	{"id":15,"type":0,"name":"Over","discount_percent":90,"original_price":3999000,"final_price":399900,"currency":"CLP","discount_expiration":1700000000}]},
	"top_sellers":{"items":[
	{"id":10,"type":0,"name":"At The Minimum","discount_percent":75,"original_price":3999000,"final_price":999700,"currency":"CLP"},
	{"id":16,"type":0,"name":"Seller","discount_percent":80,"original_price":100000000,"final_price":20000000,"currency":"CLP"}]}}`

	items, err := feed.ParseSteamDeals([]byte(document), now, 75)
	if err != nil {
		t.Fatalf("ParseSteamDeals: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items = %+v, want 2 deals", items)
	}
	first, second := items[0], items[1]
	if first.OriginalPrice != "$39.990" || first.FinalPrice != "$9.997" || first.DiscountPercent != 75 ||
		first.URL != "https://store.steampowered.com/app/10/" {
		t.Errorf("first = %+v", first)
	}
	if second.OriginalPrice != "$1.000.000" || !second.EndsAt.IsZero() {
		t.Errorf("second = %+v, want a grouped price and no end", second)
	}
}

func TestParseVideosLeavesOutAgeRestrictedAndUnknown(t *testing.T) {
	const document = `{"items":[
	{"id":"video-ok-01","snippet":{"title":"Sample dog","channelTitle":"Sample Channel","publishedAt":"2026-11-01T10:00:00Z"},"contentDetails":{"contentRating":{}}},
	{"id":"video-18-01","snippet":{"title":"Adults"},"contentDetails":{"contentRating":{"ytRating":"ytAgeRestricted"}}},
	{"id":"video-nd-01","snippet":{"title":"No details"}},
	{"id":"bad id&x=1","snippet":{"title":"Bad id"},"contentDetails":{"contentRating":{}}}]}`

	items, err := feed.ParseVideos([]byte(document))
	if err != nil {
		t.Fatalf("ParseVideos: %v", err)
	}
	if len(items) != 1 || items[0].URL != "https://www.youtube.com/watch?v=video-ok-01" || items[0].VideoChannel != "Sample Channel" {
		t.Errorf("items = %+v, want only the unrestricted video", items)
	}
}

func newClient(t *testing.T, server *httptest.Server) *feed.Client {
	t.Helper()

	client, err := feed.NewClient(server.Client())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	return client
}

func TestGetIsConditionalAndReportsNotModified(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` && r.Header.Get("If-Modified-Since") == "yesterday" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Last-Modified", "yesterday")
		_, _ = w.Write([]byte("body"))
	}))
	t.Cleanup(server.Close)
	client := newClient(t, server)

	first, err := client.Get(t.Context(), server.URL, feed.Validators{}, nil)
	if err != nil || string(first.Body) != "body" || first.NotModified {
		t.Fatalf("first = %+v, %v", first, err)
	}

	second, err := client.Get(t.Context(), server.URL, first.Validators, nil)
	if err != nil || !second.NotModified || second.Validators != first.Validators {
		t.Errorf("second = %+v, %v, want not modified with the same validators", second, err)
	}
}

func TestGetFailures(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the redirect to another host was followed")
	}))
	t.Cleanup(other.Close)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/other-host":
			http.Redirect(w, r, other.URL, http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/large":
			_, _ = w.Write([]byte(strings.Repeat("x", feed.MaxBodyBytes+1)))
		case "/limit":
			_, _ = w.Write([]byte(strings.Repeat("x", feed.MaxBodyBytes)))
		case "/moved":
			http.Redirect(w, r, "/limit", http.StatusFound)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(server.Close)
	client := newClient(t, server)

	for _, path := range []string{"/other-host", "/loop", "/large", "/forbidden"} {
		t.Run("rejects "+path, func(t *testing.T) {
			_, err := client.Get(t.Context(), server.URL+path, feed.Validators{}, nil)
			if err == nil {
				t.Error("Get succeeded, want an error")
			}
		})
	}

	t.Run("accepts the largest body behind a redirect on the same host", func(t *testing.T) {
		resp, err := client.Get(t.Context(), server.URL+"/moved", feed.Validators{}, nil)
		if err != nil || len(resp.Body) != feed.MaxBodyBytes {
			t.Errorf("Get = %d bytes, %v", len(resp.Body), err)
		}
	})

	t.Run("stops with its context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := client.Get(ctx, server.URL+"/limit", feed.Validators{}, nil)
		if err == nil {
			t.Error("Get succeeded, want an error")
		}
	})
}

func FuzzParseSources(f *testing.F) {
	for _, seed := range []string{
		rssDocument, atomDocument, "", "{}", "[]", "null",
		"<rss><channel><item><title>\u202e@everyone \u200b\u0301</title><link>https://example.com/(a)</link><pubDate>Wed, 04 Nov 2026 11:00:00 GMT</pubDate></item></channel></rss>",
		`{"items":[{"id":"abcdef","snippet":{"title":"\u202e"},"contentDetails":{}}]}`,
		`[{"id":1,"title":"(x) Giveaway","gamerpower_url":"https://example.com","end_date":"2026-11-06 23:59:00","status":"Active"}]`,
		`{"specials":{"items":[{"id":1,"name":"x","discount_percent":99,"original_price":9223372036854775807,"final_price":1,"currency":"CLP","discount_expiration":9223372036854775807}]}}`,
	} {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, raw []byte) {
		news, newsErr := feed.ParseNews(raw, now)
		epic, epicErr := feed.ParseEpic(raw, now)
		giveaways, giveawaysErr := feed.ParseGiveaways(raw, now)
		deals, dealsErr := feed.ParseSteamDeals(raw, now, 1)
		videos, videosErr := feed.ParseVideos(raw)

		for name, result := range map[string]struct {
			items []feed.Item
			err   error
		}{
			"news": {news, newsErr}, "epic": {epic, epicErr}, "giveaways": {giveaways, giveawaysErr},
			"deals": {deals, dealsErr}, "videos": {videos, videosErr},
		} {
			if result.err != nil && len(result.items) > 0 {
				t.Errorf("%s returned both items and an error", name)
			}
			if len(result.items) > feed.MaxItems {
				t.Errorf("%s returned %d items", name, len(result.items))
			}
			for _, item := range result.items {
				isWeb := strings.HasPrefix(item.URL, "https://") || strings.HasPrefix(item.URL, "http://")
				isClean := utf8.ValidString(item.Title) && !strings.ContainsAny(item.Title, "\n\u202e\u200b\x00")
				if item.Key == "" || item.Title == "" || !isWeb || !isClean {
					t.Errorf("%s returned an invalid item %+v", name, item)
				}
			}
		}
	})
}
