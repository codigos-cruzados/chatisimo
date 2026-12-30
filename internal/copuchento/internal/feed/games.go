package feed

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	epicStoreName   = "Epic Games Store"
	steamStoreName  = "Steam"
	epicStoreURL    = "https://store.epicgames.com/es-MX/"
	steamAppURL     = "https://store.steampowered.com/app/"
	steamCurrency   = "CLP"
	steamTypeApp    = 0
	freeDiscount    = 100
	centsPerPeso    = 100
	giveawayLayout  = "2006-01-02 15:04:05"
	giveawayActive  = "Active"
	giveawayUnknown = "N/A"
)

var (
	epicSlugRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*$`)
	// giveawayTitleRe splits "Game (Store) Giveaway" into the game and the store.
	giveawayTitleRe = regexp.MustCompile(`(?i)^(.+?)(?:\s*\(([^()]+)\))?(?:\s+(?:steam\s+)?key)?\s+giveaway$`)
)

type epicDocument struct {
	Data struct {
		Catalog struct {
			SearchStore struct {
				Elements []epicElement `json:"elements"`
			} `json:"searchStore"`
		} `json:"Catalog"`
	} `json:"data"`
}

type epicElement struct {
	ID            string        `json:"id"`
	Title         string        `json:"title"`
	ProductSlug   string        `json:"productSlug"`
	OfferMappings []epicMapping `json:"offerMappings"`
	CatalogNs     struct {
		Mappings []epicMapping `json:"mappings"`
	} `json:"catalogNs"`
	Price struct {
		TotalPrice struct {
			OriginalPrice int64 `json:"originalPrice"`
			FmtPrice      struct {
				OriginalPrice string `json:"originalPrice"`
			} `json:"fmtPrice"`
		} `json:"totalPrice"`
	} `json:"price"`
	Promotions *struct {
		PromotionalOffers []struct {
			PromotionalOffers []epicOffer `json:"promotionalOffers"`
		} `json:"promotionalOffers"`
	} `json:"promotions"`
}

type epicMapping struct {
	PageSlug string `json:"pageSlug"`
}

type epicOffer struct {
	StartDate       time.Time `json:"startDate"`
	EndDate         time.Time `json:"endDate"`
	DiscountSetting struct {
		DiscountPercentage *int `json:"discountPercentage"`
	} `json:"discountSetting"`
}

// ParseEpic returns the games of the Epic Games free promotions document that are free at now.
// Upcoming promotions are left out.
func ParseEpic(raw []byte, now time.Time) ([]Item, error) {
	var document epicDocument
	err := json.Unmarshal(raw, &document)
	if err != nil {
		return nil, fmt.Errorf("feed: decode epic promotions: %w", err)
	}

	var items []Item
	for _, element := range document.Data.Catalog.SearchStore.Elements {
		title := cleanText(element.Title, maxTitleRunes)
		endsAt, isFree := element.freeUntil(now)
		if title == "" || element.ID == "" || !isFree {
			continue
		}

		originalPrice := ""
		if element.Price.TotalPrice.OriginalPrice > 0 {
			originalPrice = cleanText(element.Price.TotalPrice.FmtPrice.OriginalPrice, maxLabelRunes)
		}

		items = append(items, Item{
			Key:           "epic:" + element.ID + ":" + strconv.FormatInt(endsAt.Unix(), 10),
			Title:         title,
			URL:           element.url(),
			Store:         epicStoreName,
			OriginalPrice: originalPrice,
			EndsAt:        endsAt.UTC(),
		})
	}

	return capItems(items), nil
}

// freeUntil returns when the promotion that makes the game free at now ends.
func (e epicElement) freeUntil(now time.Time) (time.Time, bool) {
	if e.Promotions == nil {
		return time.Time{}, false
	}

	for _, group := range e.Promotions.PromotionalOffers {
		for _, offer := range group.PromotionalOffers {
			// Epic writes the percentage left to pay, so zero is a free game.
			percentage := offer.DiscountSetting.DiscountPercentage
			isFree := percentage != nil && *percentage == 0
			isActive := !now.Before(offer.StartDate) && now.Before(offer.EndDate)
			if isFree && isActive {
				return offer.EndDate, true
			}
		}
	}

	return time.Time{}, false
}

// url returns the product page, or the free games page when the element names no product.
func (e epicElement) url() string {
	slugs := []string{strings.TrimSuffix(e.ProductSlug, "/home")}
	for _, mapping := range slices.Concat(e.OfferMappings, e.CatalogNs.Mappings) {
		slugs = append(slugs, mapping.PageSlug)
	}

	for _, slug := range slugs {
		if epicSlugRe.MatchString(slug) {
			return epicStoreURL + "p/" + slug
		}
	}

	return epicStoreURL + "free-games"
}

type giveaway struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Worth     string `json:"worth"`
	URL       string `json:"gamerpower_url"`
	Platforms string `json:"platforms"`
	EndDate   string `json:"end_date"`
	Status    string `json:"status"`
}

// ParseGiveaways returns the active giveaways of the GamerPower document that have an end date
// after now. A giveaway without one is not known to be a limited offer, so it is left out.
func ParseGiveaways(raw []byte, now time.Time) ([]Item, error) {
	var giveaways []giveaway
	err := json.Unmarshal(raw, &giveaways)
	if err != nil {
		return nil, fmt.Errorf("feed: decode giveaways: %w", err)
	}

	var items []Item
	for _, entry := range giveaways {
		endsAt, dateErr := time.Parse(giveawayLayout, entry.EndDate)
		isOpen := dateErr == nil && now.Before(endsAt) && entry.Status == giveawayActive
		title, store := splitGiveawayTitle(entry)
		link, isWeb := canonicalURL(entry.URL)
		if entry.ID == 0 || title == "" || !isOpen || !isWeb {
			continue
		}

		originalPrice := ""
		if entry.Worth != giveawayUnknown && strings.HasPrefix(entry.Worth, "$") {
			originalPrice = "US" + cleanText(entry.Worth, maxLabelRunes)
		}

		items = append(items, Item{
			Key:           "gamerpower:" + strconv.FormatInt(entry.ID, 10),
			Title:         title,
			URL:           link,
			Store:         store,
			OriginalPrice: originalPrice,
			EndsAt:        endsAt.UTC(),
		})
	}

	return capItems(items), nil
}

func splitGiveawayTitle(entry giveaway) (title, store string) {
	title = cleanText(entry.Title, maxTitleRunes)
	store = cleanText(entry.Platforms, maxLabelRunes)

	parts := giveawayTitleRe.FindStringSubmatch(title)
	if parts == nil {
		return title, store
	}
	if parts[2] != "" {
		store = parts[2]
	}

	return parts[1], store
}

type steamDocument struct {
	Specials    steamCategory `json:"specials"`
	TopSellers  steamCategory `json:"top_sellers"`
	NewReleases steamCategory `json:"new_releases"`
}

type steamCategory struct {
	Items []steamItem `json:"items"`
}

type steamItem struct {
	ID              int64  `json:"id"`
	Type            int    `json:"type"`
	Name            string `json:"name"`
	DiscountPercent int    `json:"discount_percent"`
	OriginalPrice   int64  `json:"original_price"`
	FinalPrice      int64  `json:"final_price"`
	Currency        string `json:"currency"`
	Expiration      int64  `json:"discount_expiration"`
}

// ParseSteamDeals returns the games of the Steam featured categories document discounted by at
// least minDiscount percent at now. Free games are left out.
func ParseSteamDeals(raw []byte, now time.Time, minDiscount int) ([]Item, error) {
	var document steamDocument
	err := json.Unmarshal(raw, &document)
	if err != nil {
		return nil, fmt.Errorf("feed: decode steam deals: %w", err)
	}

	var items []Item
	seen := map[int64]bool{}
	for _, entry := range slices.Concat(document.Specials.Items, document.TopSellers.Items, document.NewReleases.Items) {
		title := cleanText(entry.Name, maxTitleRunes)
		isGame := entry.ID > 0 && entry.Type == steamTypeApp && title != "" && entry.Currency == steamCurrency
		isDeal := entry.DiscountPercent >= minDiscount && entry.DiscountPercent < freeDiscount &&
			entry.FinalPrice > 0 && entry.FinalPrice < entry.OriginalPrice
		endsAt := time.Unix(entry.Expiration, 0).UTC()
		isOver := entry.Expiration > 0 && !now.Before(endsAt)
		if !isGame || !isDeal || isOver || seen[entry.ID] {
			continue
		}
		seen[entry.ID] = true

		if entry.Expiration <= 0 {
			endsAt = time.Time{}
		}

		id := strconv.FormatInt(entry.ID, 10)
		items = append(items, Item{
			Key:             "steam:" + id + ":" + strconv.FormatInt(entry.Expiration, 10),
			Title:           title,
			URL:             steamAppURL + id + "/",
			Store:           steamStoreName,
			OriginalPrice:   formatCLP(entry.OriginalPrice),
			FinalPrice:      formatCLP(entry.FinalPrice),
			DiscountPercent: entry.DiscountPercent,
			EndsAt:          endsAt,
		})
	}

	return capItems(items), nil
}

// formatCLP writes an amount in hundredths of a peso the Chilean way: 1499000 is "$14.990".
func formatCLP(hundredths int64) string {
	digits := strconv.FormatInt(hundredths/centsPerPeso, 10)

	var b strings.Builder
	b.WriteByte('$')
	for i := range len(digits) {
		isGroupStart := i > 0 && (len(digits)-i)%3 == 0
		if isGroupStart {
			b.WriteByte('.')
		}
		b.WriteByte(digits[i])
	}

	return b.String()
}
