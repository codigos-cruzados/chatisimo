package feed

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// newsDocument holds the entries of an RSS 2.0, RSS 1.0 or Atom document.
type newsDocument struct {
	XMLName xml.Name
	RSS     []newsEntry `xml:"channel>item"`
	RDF     []newsEntry `xml:"item"`
	Atom    []newsEntry `xml:"entry"`
}

type newsEntry struct {
	Titles       []newsText `xml:"title"`
	Links        []newsLink `xml:"link"`
	Descriptions []newsText `xml:"description"`
	Summaries    []newsText `xml:"summary"`
	PubDates     []string   `xml:"pubDate"`
	Published    []string   `xml:"published"`
	Updated      []string   `xml:"updated"`
	Dates        []string   `xml:"date"`
}

type newsText struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
}

type newsLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Text string `xml:",chardata"`
}

// ParseNews reads an RSS or Atom document and returns its newest entries first. Entries without a
// title, a web link or a date are left out, and a date after now becomes now.
func ParseNews(raw []byte, now time.Time) ([]Item, error) {
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	decoder.Strict = false
	decoder.Entity = xml.HTMLEntity

	var document newsDocument
	err := decoder.Decode(&document)
	if err != nil {
		return nil, fmt.Errorf("feed: decode news: %w", err)
	}

	root := document.XMLName.Local
	isFeed := root == "rss" || root == "feed" || root == "RDF"
	if !isFeed {
		return nil, errors.New("feed: document is not a feed")
	}

	entries := slices.Concat(document.RSS, document.RDF, document.Atom)
	items := make([]Item, 0, len(entries))
	for _, entry := range entries {
		item, isComplete := entry.item(now)
		if isComplete {
			items = append(items, item)
		}
	}

	slices.SortStableFunc(items, func(a, b Item) int {
		return b.PublishedAt.Compare(a.PublishedAt)
	})

	return capItems(items), nil
}

func (e newsEntry) item(now time.Time) (Item, bool) {
	title := cleanText(firstText(e.Titles), maxTitleRunes)
	link, hasLink := e.link()
	publishedAt, hasDate := e.date()
	isComplete := title != "" && hasLink && hasDate
	if !isComplete {
		return Item{}, false
	}

	if publishedAt.After(now) {
		publishedAt = now
	}

	summary := firstText(e.Descriptions)
	if summary == "" {
		summary = firstText(e.Summaries)
	}

	item := Item{
		Key:         link,
		Title:       title,
		URL:         link,
		Summary:     cleanText(summary, maxSummaryRunes),
		PublishedAt: publishedAt.UTC(),
	}

	return item, true
}

// firstText returns the first element that belongs to the feed itself, not to an extension such as
// media:title.
func firstText(texts []newsText) string {
	for _, text := range texts {
		space := text.XMLName.Space
		isExtension := space != "" && space != "http://www.w3.org/2005/Atom" && space != "http://purl.org/rss/1.0/"
		if !isExtension {
			return text.Text
		}
	}

	return ""
}

func (e newsEntry) link() (string, bool) {
	for _, link := range e.Links {
		isAlternate := link.Rel == "" || link.Rel == "alternate"
		if !isAlternate {
			continue
		}

		raw := link.Href
		if raw == "" {
			raw = link.Text
		}

		canonical, isWeb := canonicalURL(raw)
		if isWeb {
			return canonical, true
		}
	}

	return "", false
}

func (e newsEntry) date() (time.Time, bool) {
	for _, raw := range slices.Concat(e.PubDates, e.Published, e.Dates, e.Updated) {
		parsed, isDate := parseDate(raw)
		if isDate {
			return parsed, true
		}
	}

	return time.Time{}, false
}

func parseDate(raw string) (time.Time, bool) {
	const (
		minYear = 2000
		maxYear = 2200
	)

	trimmed := strings.TrimSpace(raw)
	for _, layout := range []string{
		"Mon, 2 Jan 2006 15:04:05 -0700",
		"Mon, 2 Jan 2006 15:04:05 MST",
		"2 Jan 2006 15:04:05 -0700",
		time.RFC3339,
	} {
		parsed, err := time.Parse(layout, trimmed)
		if err != nil {
			continue
		}

		isPlausible := parsed.Year() >= minYear && parsed.Year() < maxYear

		return parsed, isPlausible
	}

	return time.Time{}, false
}

func capItems(items []Item) []Item {
	if len(items) > MaxItems {
		return items[:MaxItems]
	}

	return items
}
