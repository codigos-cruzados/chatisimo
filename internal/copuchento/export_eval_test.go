//go:build eval

package copuchento

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento/internal/store"
)

// ClassifyForEval asks model about a headline of topic with the production prompt, parser and
// rules, and returns the Spanish post with whether it would be posted. RawJoke is what the model
// wrote before the cleaner. It lets the local evaluation run without a database.
func ClassifyForEval(
	ctx context.Context, model Model, clock Clock, topic Topic, title string,
) (post Post, isPostable, isModelTragedy bool, rawJoke string, err error) {
	svc := &Service{model: model, clock: clock, logger: slog.New(slog.DiscardHandler)}
	item := store.Item{Topic: string(topic), Key: "eval", Title: title}

	answer, err := svc.askAboutItem(ctx, settings{jokePrompt: DefaultJokePrompt}, item)
	if err != nil {
		return Post{}, false, false, "", fmt.Errorf("classify for eval: %w", err)
	}
	classified := applyAnswer(item, answer)

	return itemPost(classified, LocaleESCL), classified.Postable, *answer.Tragedy, answer.JokeES, nil
}
