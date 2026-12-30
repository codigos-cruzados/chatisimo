package copuchentocmd

import (
	"strings"
	"unicode/utf8"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
	"github.com/codigos-cruzados/chatisimo/internal/discord/internal/render"
)

const (
	maxMessageRunes = 2000
	separator       = " · "
)

// linkEscaper keeps a URL from closing the masked link that holds it.
var linkEscaper = strings.NewReplacer("(", "%28", ")", "%29", "<", "%3C", ">", "%3E", " ", "%20")

func topicIcon(topic copuchento.Topic) string {
	switch topic {
	case copuchento.TopicAI:
		return "🤖"
	case copuchento.TopicFreeGames:
		return "🎮"
	case copuchento.TopicPolitics:
		return "🏛️"
	case copuchento.TopicBlunders:
		return "🤦"
	case copuchento.TopicAgeOfEmpires:
		return "🏰"
	case copuchento.TopicRocketLeague:
		return "🚗"
	case copuchento.TopicViralVideos:
		return "📹"
	case copuchento.TopicGaming:
		return "🕹️"
	case copuchento.TopicDeals:
		return "💸"
	default:
		return "👀"
	}
}

// RenderPost returns the message of post in its locale. Text of the source and of the model is
// escaped, so it cannot format, link or mention.
func RenderPost(post copuchento.Post) string {
	heading := topicIcon(post.Topic) + " **" + text(post.Locale, topicText(post.Topic)) + "**"

	if post.JokeKind != "" {
		return heading + separator + text(post.Locale, jokeKindText(post.JokeKind)) + "\n" + render.Text(post.Joke)
	}

	headline := "**[" + render.Text(post.Title) + "](" + linkEscaper.Replace(post.URL) + ")**"

	switch post.Topic {
	case copuchento.TopicFreeGames:
		heading += separator + render.Text(post.Store)
		headline += separator + freePrice(post)
	case copuchento.TopicDeals:
		heading += separator + render.Text(post.Store)
		headline += separator + text(post.Locale, textDiscount,
			render.Text(post.OriginalPrice), render.Text(post.FinalPrice), post.DiscountPercent)
	case copuchento.TopicViralVideos:
		heading += separator + render.Text(post.VideoChannel)
	default:
		heading += separator + render.Text(post.Source) + separator + render.TimestampRelative(post.PublishedAt)
	}

	lines := []string{heading, headline}
	comment := renderComment(post)
	if comment != "" {
		lines = append(lines, comment)
	}

	return strings.Join(lines, "\n")
}

func freePrice(post copuchento.Post) string {
	free := text(post.Locale, textFree)
	if !post.EndsAt.IsZero() {
		free = text(post.Locale, textFreeUntil, render.TimestampFull(post.EndsAt))
	}
	if post.OriginalPrice == "" {
		return free
	}

	return "~~" + render.Text(post.OriginalPrice) + "~~ " + free
}

func renderComment(post copuchento.Post) string {
	joke := render.Text(post.Joke)
	if post.Verdict == "" {
		return joke
	}

	verdict := text(post.Locale, verdictText(post.Verdict))
	if joke == "" {
		return text(post.Locale, textVerdict, verdict)
	}

	return text(post.Locale, textVerdictJoke, verdict, joke)
}

// renderLatest joins the posts that fit in one message.
func renderLatest(locale copuchento.Locale, posts []copuchento.Post) string {
	blocks := make([]string, 0, len(posts))
	for _, post := range posts {
		blocks = append(blocks, RenderPost(post))
	}
	if len(blocks) == 0 {
		return text(locale, textLatestEmpty)
	}

	return joinFitting(blocks, "\n\n")
}

func renderSubscriptions(locale copuchento.Locale, subs []copuchento.Subscription) string {
	if len(subs) == 0 {
		return text(locale, textListEmpty)
	}

	lines := []string{text(locale, textListTitle)}
	previous := ""
	for _, sub := range subs {
		label := text(locale, topicText(sub.Topic))
		if sub.Locale != copuchento.LocaleESCL {
			label += " (" + string(sub.Locale) + ")"
		}

		if sub.ChannelID == previous {
			lines[len(lines)-1] += ", " + label

			continue
		}

		lines = append(lines, "- "+channelMention(sub.ChannelID)+": "+label)
		previous = sub.ChannelID
	}

	return joinFitting(lines, "\n")
}

// joinFitting joins blocks until the next one would pass Discord's message limit, and then ends
// with an ellipsis.
func joinFitting(blocks []string, glue string) string {
	const ellipsis = "…"
	room := maxMessageRunes - utf8.RuneCountInString(glue+ellipsis)

	joined := blocks[0]
	for _, block := range blocks[1:] {
		next := joined + glue + block
		if utf8.RuneCountInString(next) > room {
			return joined + glue + ellipsis
		}
		joined = next
	}

	return joined
}

// channelMention links the channel. The ID was validated when the subscription was made.
func channelMention(id string) string {
	return "<#" + id + ">"
}
