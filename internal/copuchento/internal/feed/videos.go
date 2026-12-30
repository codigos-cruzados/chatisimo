package feed

import (
	"encoding/json"
	"fmt"
	"regexp"
	"time"
)

const (
	videoURL          = "https://www.youtube.com/watch?v="
	ageRestrictedMark = "ytAgeRestricted"
)

var videoIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)

type videoDocument struct {
	Items []struct {
		ID      string `json:"id"`
		Snippet struct {
			Title        string    `json:"title"`
			Description  string    `json:"description"`
			ChannelTitle string    `json:"channelTitle"`
			PublishedAt  time.Time `json:"publishedAt"`
		} `json:"snippet"`
		ContentDetails *struct {
			ContentRating struct {
				YTRating string `json:"ytRating"`
			} `json:"contentRating"`
		} `json:"contentDetails"`
	} `json:"items"`
}

// ParseVideos returns the videos of a YouTube videos.list document. Age-restricted videos are left
// out, and so is a video whose details are missing, because its restriction is unknown.
func ParseVideos(raw []byte) ([]Item, error) {
	var document videoDocument
	err := json.Unmarshal(raw, &document)
	if err != nil {
		return nil, fmt.Errorf("feed: decode videos: %w", err)
	}

	var items []Item
	for _, video := range document.Items {
		isAllowed := video.ContentDetails != nil && video.ContentDetails.ContentRating.YTRating != ageRestrictedMark
		title := cleanText(video.Snippet.Title, maxTitleRunes)
		if !isAllowed || title == "" || !videoIDRe.MatchString(video.ID) {
			continue
		}

		items = append(items, Item{
			Key:          "youtube:" + video.ID,
			Title:        title,
			URL:          videoURL + video.ID,
			Summary:      cleanText(video.Snippet.Description, maxSummaryRunes),
			PublishedAt:  video.Snippet.PublishedAt.UTC(),
			VideoChannel: cleanText(video.Snippet.ChannelTitle, maxLabelRunes),
		})
	}

	return capItems(items), nil
}
