// Package feed downloads the sources of the copuchento module and turns their RSS, Atom and JSON
// documents into items. Everything it reads is untrusted text.
package feed

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxBodyBytes is the largest document Get accepts. A feed with whole articles takes several MiB.
	MaxBodyBytes = 16 << 20
	// MaxItems is the most items a parser returns for one document.
	MaxItems = 50

	requestTimeout  = 10 * time.Second
	maxRedirects    = 3
	maxTitleRunes   = 250
	maxSummaryRunes = 500
	maxLabelRunes   = 80
	maxURLBytes     = 700
	userAgent       = "Chatisimo/1.0 (feed reader)"
)

// htmlTagRe matches an HTML tag left in a title or a summary.
var htmlTagRe = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)

// Item is one entry of a source. A field the source does not carry is zero.
type Item struct {
	// Key identifies the entry inside its topic.
	Key             string
	Title           string
	URL             string
	Summary         string
	PublishedAt     time.Time
	Store           string
	OriginalPrice   string
	FinalPrice      string
	DiscountPercent int
	EndsAt          time.Time
	VideoChannel    string
}

// Validators are the values that make the next request conditional.
type Validators struct {
	ETag         string
	LastModified string
}

// Response is a downloaded document. NotModified means the source has nothing new and Body is empty.
type Response struct {
	Body        []byte
	Validators  Validators
	NotModified bool
}

// Client downloads sources with a bounded time and size.
type Client struct {
	http *http.Client
}

// NewClient returns a Client over a copy of base that follows redirects only inside the host of the
// source.
func NewClient(base *http.Client) (*Client, error) {
	if base == nil {
		return nil, errors.New("feed: nil http client")
	}

	restricted := *base
	restricted.CheckRedirect = checkRedirect

	return &Client{http: &restricted}, nil
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return errors.New("feed: too many redirects")
	}

	isSameOrigin := req.URL.Scheme == via[0].URL.Scheme && req.URL.Host == via[0].URL.Host
	if !isSameOrigin {
		return errors.New("feed: redirect to another host")
	}

	return nil
}

// Get downloads rawURL. known makes the request conditional and header adds request headers.
func (c *Client) Get(ctx context.Context, rawURL string, known Validators, header http.Header) (Response, error) {
	if ctx == nil {
		return Response{}, errors.New("feed: nil context")
	}

	callCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Response{}, fmt.Errorf("feed: build request: %w", err)
	}

	for name, values := range header {
		req.Header[name] = values
	}
	req.Header.Set("User-Agent", userAgent)
	if known.ETag != "" {
		req.Header.Set("If-None-Match", known.ETag)
	}
	if known.LastModified != "" {
		req.Header.Set("If-Modified-Since", known.LastModified)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return Response{}, fmt.Errorf("feed: request: %w", err)
	}
	defer func() {
		// The body was only read, so a failed close loses nothing.
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusNotModified {
		return Response{Validators: known, NotModified: true}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return Response{}, fmt.Errorf("feed: unexpected status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
	if err != nil {
		return Response{}, fmt.Errorf("feed: read body: %w", err)
	}
	if len(body) > MaxBodyBytes {
		return Response{}, fmt.Errorf("feed: body exceeds %d bytes", MaxBodyBytes)
	}

	out := Response{
		Body: body,
		Validators: Validators{
			ETag:         resp.Header.Get("ETag"),
			LastModified: resp.Header.Get("Last-Modified"),
		},
	}

	return out, nil
}

// cleanText turns source text into one plain line of at most maxRunes runes: entities decoded, tags,
// control and invisible characters removed.
func cleanText(raw string, maxRunes int) string {
	decoded := html.UnescapeString(strings.ToValidUTF8(raw, ""))
	withoutTags := htmlTagRe.ReplaceAllString(decoded, " ")

	visible := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}

		return r
	}, withoutTags)

	line := strings.Join(strings.Fields(visible), " ")
	if utf8.RuneCountInString(line) <= maxRunes {
		return line
	}

	const ellipsis = "..."
	cut := string([]rune(line)[:maxRunes-len(ellipsis)])

	return strings.TrimSpace(cut) + ellipsis
}

// canonicalURL returns raw without its fragment and tracking parameters, so the same page always
// gives the same text. It reports false for anything but an absolute http or https URL.
func canonicalURL(raw string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}

	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	isWeb := parsed.Scheme == "http" || parsed.Scheme == "https"
	if !isWeb || parsed.Hostname() == "" || parsed.User != nil {
		return "", false
	}

	parsed.Fragment = ""
	parsed.RawFragment = ""

	query := parsed.Query()
	for name := range query {
		lower := strings.ToLower(name)
		isTracking := strings.HasPrefix(lower, "utm_") || lower == "fbclid" || lower == "gclid"
		if isTracking {
			query.Del(name)
		}
	}
	parsed.RawQuery = query.Encode()

	canonical := parsed.String()
	if len(canonical) > maxURLBytes {
		return "", false
	}

	return canonical, true
}
