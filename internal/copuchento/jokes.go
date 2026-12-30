package copuchento

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento/internal/store"
)

const (
	// recentJokes is how many past jokes of a topic a new one must differ from.
	recentJokes = 14

	dailyJokeRules = "Write the daily joke of a game for its fans. You receive a JSON object with the game, " +
		"the kind of joke and the recent jokes.\n" +
		"Do not repeat or rephrase any recent joke. Invent no patches, dates, results or real people.\n" +
		"Answer ONLY with a JSON object with the fields \"es\" (the joke in Chilean Spanish) and \"en\" " +
		"(the same joke in English)."
)

//go:embed jokes.json
var rawFallbackJokes []byte

type jokeText struct {
	ES string `json:"es"`
	EN string `json:"en"`
}

// fallbackJokes returns the fixed jokes by topic and kind.
var fallbackJokes = sync.OnceValue(func() map[Topic]map[JokeKind][]jokeText {
	var jokes map[Topic]map[JokeKind][]jokeText
	err := json.Unmarshal(rawFallbackJokes, &jokes)
	if err != nil {
		panic("copuchento: invalid embedded jokes: " + err.Error())
	}

	return jokes
})

type jokeQuestion struct {
	Game   string   `json:"game"`
	Kind   string   `json:"kind"`
	Recent []string `json:"recent_jokes"`
}

func (k JokeKind) description() string {
	switch k {
	case JokeTip:
		return "a terrible gameplay tip given with total confidence"
	case JokeExcuse:
		return "an excuse for losing or missing a play"
	case JokeCivilization:
		return "a joke about one civilization of the game"
	case JokeDictionary:
		return "a dictionary entry: a game term, a colon and a sarcastic definition"
	case JokeMatchmaking:
		return "a joke about ranks, quick chat or random teammates"
	default:
		panic("copuchento: joke kind without description: " + string(k))
	}
}

func (t Topic) gameName() string {
	if t == TopicRocketLeague {
		return "Rocket League"
	}

	return "Age of Empires II"
}

// sendDailyJoke posts the joke of the day of topic in the channels that lack it, once it is due.
// The caller holds the topic lock.
func (s *Service) sendDailyJoke(ctx context.Context, cfg settings, topic Topic, subs []store.Subscription) error {
	now := s.clock.Now().In(s.location)
	isDue := len(topic.jokeKinds()) > 0 && clockTimeOf(now) >= cfg.jokeTime(topic)
	if !isDue {
		return nil
	}

	key := "joke:" + string(topic) + ":" + now.Format(time.DateOnly)
	var joke store.Joke

	for _, sub := range subs {
		isDelivered, err := s.store.HasDelivery(ctx, sub.ChannelID, key)
		if err != nil {
			return fmt.Errorf("send daily joke: %w", err)
		}
		if isDelivered {
			continue
		}

		if joke.Kind == "" {
			joke, err = s.jokeOfDay(ctx, cfg, topic, now)
			if err != nil {
				return err
			}
		}

		locale := Locale(sub.Locale)
		post := Post{
			ID:       key,
			Topic:    topic,
			Locale:   locale,
			Joke:     pickJoke(locale, joke.TextES, joke.TextEN),
			JokeKind: JokeKind(joke.Kind),
		}
		_, err = s.deliver(ctx, cfg, sub, post, "joke:"+key, 0)
		if err != nil {
			return err
		}
	}

	return nil
}

// jokeOfDay returns the stored joke of the day, or creates it: the next kind in the rotation, from
// the model when it gives a new one and from the fixed list otherwise.
func (s *Service) jokeOfDay(ctx context.Context, cfg settings, topic Topic, day time.Time) (store.Joke, error) {
	recent, err := s.store.RecentJokes(ctx, string(topic), recentJokes)
	if err != nil {
		return store.Joke{}, fmt.Errorf("get daily joke: %w", err)
	}

	today := day.Format(time.DateOnly)
	hasToday := len(recent) > 0 && recent[0].Day.Format(time.DateOnly) == today
	if hasToday {
		return recent[0], nil
	}

	kind := nextJokeKind(topic, recent)
	text, isNew := s.writeJoke(ctx, cfg, topic, kind, recent)
	if !isNew {
		text = pickFallbackJoke(topic, kind, recent)
	}

	stored, err := s.store.PutJoke(ctx, store.Joke{
		Topic: string(topic), Day: day, Kind: string(kind), TextES: text.ES, TextEN: text.EN,
	})
	if err != nil {
		return store.Joke{}, fmt.Errorf("get daily joke: %w", err)
	}

	return stored, nil
}

func nextJokeKind(topic Topic, recent []store.Joke) JokeKind {
	kinds := topic.jokeKinds()
	if len(recent) == 0 {
		return kinds[0]
	}

	// An unknown last kind gives index -1, so the rotation starts again.
	last := slices.Index(kinds, JokeKind(recent[0].Kind))

	return kinds[(last+1)%len(kinds)]
}

func (s *Service) writeJoke(
	ctx context.Context, cfg settings, topic Topic, kind JokeKind, recent []store.Joke,
) (jokeText, bool) {
	question := jokeQuestion{Game: topic.gameName(), Kind: kind.description(), Recent: []string{}}
	for _, joke := range recent {
		question.Recent = append(question.Recent, joke.TextES)
	}

	var answer jokeText
	err := s.askModel(ctx, cfg.jokePrompt+"\n\n"+dailyJokeRules, question, &answer)
	if err != nil {
		return jokeText{}, false
	}

	text := jokeText{ES: cleanJoke(answer.ES, LocaleESCL), EN: cleanJoke(answer.EN, LocaleENUS)}
	isUsable := text.ES != "" && text.EN != "" && !isRecentJoke(text, recent)

	return text, isUsable
}

func isRecentJoke(text jokeText, recent []store.Joke) bool {
	return slices.ContainsFunc(recent, func(joke store.Joke) bool {
		return foldText(joke.TextES) == foldText(text.ES) || foldText(joke.TextEN) == foldText(text.EN)
	})
}

// pickFallbackJoke returns the first fixed joke of the kind that is not recent. The list of a kind
// is longer than the times the rotation brings the kind up among the recent jokes, so the last one
// is only a guard.
func pickFallbackJoke(topic Topic, kind JokeKind, recent []store.Joke) jokeText {
	jokes := fallbackJokes()[topic][kind]
	for _, text := range jokes {
		if !isRecentJoke(text, recent) {
			return text
		}
	}

	return jokes[len(jokes)-1]
}

func pickJoke(locale Locale, es, en string) string {
	if locale == LocaleENUS {
		return en
	}

	return es
}
