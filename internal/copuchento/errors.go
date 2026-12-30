package copuchento

import "errors"

// Errors returned by Service and the parsers. Callers match them with errors.Is and errors.As.
var (
	// ErrInvalidInput reports an invalid parameter or setting value.
	ErrInvalidInput = errors.New("copuchento: invalid input")
	// ErrForbidden reports that the caller may not manage the server's subscriptions.
	ErrForbidden = errors.New("copuchento: forbidden")
	// ErrTopicUnavailable reports a topic that needs an app secret that is not set.
	ErrTopicUnavailable = errors.New("copuchento: topic is unavailable")
	// ErrNotSubscribed reports that the channel has no subscription to remove.
	ErrNotSubscribed = errors.New("copuchento: channel is not subscribed")
	// ErrUndeliverable is matched by a PostSender error when the channel can never get the post,
	// for example because it was deleted. The post is not retried.
	ErrUndeliverable = errors.New("copuchento: channel is undeliverable")
)

// InputError reports one invalid field. It matches ErrInvalidInput and never carries the value.
type InputError struct {
	Field  string
	Reason string
}

// Error returns the field name and the reason.
func (e *InputError) Error() string {
	text := ErrInvalidInput.Error() + ": " + e.Field + " " + e.Reason
	return text
}

// Is reports whether target is ErrInvalidInput.
func (e *InputError) Is(target error) bool {
	return target == ErrInvalidInput
}
