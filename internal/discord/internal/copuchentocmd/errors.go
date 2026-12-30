package copuchentocmd

import (
	"errors"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
	"github.com/codigos-cruzados/chatisimo/internal/discord/internal/router"
)

var (
	// ErrGuildOnly reports that a command was used outside a server.
	ErrGuildOnly = errors.New("copuchentocmd: command works only in a server")
	// ErrInvalidChannel reports that the chosen channel is not a text channel of the server.
	ErrInvalidChannel = errors.New("copuchentocmd: channel is not a text channel of this server")
)

// TryMapError maps an error of the copuchento module or of this package to a rejection in the
// locale attached by the router. It returns false for any other error.
func TryMapError(_ string, err error) (router.Rejection, bool) {
	locale := resolveLocale(router.ErrorLocale(err))

	for _, mapping := range []struct {
		target  error
		id      msgID
		outcome string
	}{
		{ErrGuildOnly, textErrGuildOnly, "rejected:guild_only"},
		{copuchento.ErrForbidden, textErrForbidden, "rejected:forbidden"},
		{ErrInvalidChannel, textErrInvalidChannel, "rejected:invalid_input"},
		{copuchento.ErrTopicUnavailable, textErrTopicUnavailable, "rejected:topic_unavailable"},
		{copuchento.ErrNotSubscribed, textErrNotSubscribed, "rejected:not_subscribed"},
		{copuchento.ErrInvalidInput, textErrInvalidInput, "rejected:invalid_input"},
	} {
		if errors.Is(err, mapping.target) {
			return router.Rejection{Text: text(locale, mapping.id), Outcome: mapping.outcome}, true
		}
	}

	return router.Rejection{}, false
}
