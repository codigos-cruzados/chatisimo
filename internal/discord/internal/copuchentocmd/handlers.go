package copuchentocmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
	"github.com/disgoorg/snowflake/v2"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
	"github.com/codigos-cruzados/chatisimo/internal/discord/internal/router"
)

// Service is the part of the copuchento module the commands call.
type Service interface {
	Subscribe(
		ctx context.Context, scope copuchento.GuildScope, sub copuchento.Subscription,
	) (copuchento.Subscription, error)
	Unsubscribe(ctx context.Context, scope copuchento.GuildScope, channelID string, topic copuchento.Topic) error
	Subscriptions(ctx context.Context, scope copuchento.GuildScope) ([]copuchento.Subscription, error)
	Latest(ctx context.Context, q copuchento.LatestQuery) ([]copuchento.Post, error)
}

// Handlers runs the commands of El Copuchento.
type Handlers struct {
	service Service
}

// New returns the handlers backed by service.
func New(service Service) (*Handlers, error) {
	if service == nil {
		return nil, errors.New("copuchentocmd: service is nil")
	}

	return &Handlers{service: service}, nil
}

// Register binds the command routes onto r.
func (h *Handlers) Register(r *router.Router) {
	r.SlashCommand(pathLatest, h.handleLatest)
	r.SlashCommand(pathSubscribe, h.handleSubscribe)
	r.SlashCommand(pathUnsubscribe, h.handleUnsubscribe)
	r.SlashCommand(pathList, h.handleList)
}

func (h *Handlers) handleLatest(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	req, locale := requestAndLocale(e.Ctx)
	if !req.InGuild() {
		return ErrGuildOnly
	}

	options, err := ParseOptions(data)
	if err != nil {
		return err
	}

	// The sources and the model take longer than Discord waits for a first answer.
	err = req.DeferEphemeral(e.Ctx)
	if err != nil {
		return err //nolint:wrapcheck // the router reduces REST errors to status and code
	}

	posts, err := h.service.Latest(e.Ctx, copuchento.LatestQuery{
		GuildID:   req.GuildID().String(),
		ChannelID: e.Channel().ID().String(),
		Topic:     options.Topic,
		Locale:    locale,
	})
	if err != nil {
		return fmt.Errorf("get latest copuchas: %w", err)
	}

	content := renderLatest(locale, posts)
	flags := discord.MessageFlagSuppressEmbeds

	return req.EditOriginal(e.Ctx, discord.MessageUpdate{Content: &content, Flags: &flags}) //nolint:wrapcheck // the router reduces REST errors to status and code
}

func (h *Handlers) handleSubscribe(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	req, locale := requestAndLocale(e.Ctx)
	scope, err := managerScope(req)
	if err != nil {
		return err
	}

	options, err := ParseOptions(data)
	if err != nil {
		return err
	}

	sub, err := h.service.Subscribe(e.Ctx, scope, copuchento.Subscription{
		ChannelID: options.ChannelID,
		Topic:     options.Topic,
		Locale:    options.Locale,
	})
	if err != nil {
		return fmt.Errorf("subscribe channel: %w", err)
	}

	return reply(e.Ctx, req, text(locale, textSubscribed, channelMention(sub.ChannelID), text(locale, topicText(sub.Topic))))
}

func (h *Handlers) handleUnsubscribe(data discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	req, locale := requestAndLocale(e.Ctx)
	scope, err := managerScope(req)
	if err != nil {
		return err
	}

	options, err := ParseOptions(data)
	if err != nil {
		return err
	}

	err = h.service.Unsubscribe(e.Ctx, scope, options.ChannelID, options.Topic)
	if err != nil {
		return fmt.Errorf("unsubscribe channel: %w", err)
	}

	channel := channelMention(options.ChannelID)
	if options.Topic == "" {
		return reply(e.Ctx, req, text(locale, textUnsubscribedAll, channel))
	}

	return reply(e.Ctx, req, text(locale, textUnsubscribed, channel, text(locale, topicText(options.Topic))))
}

func (h *Handlers) handleList(_ discord.SlashCommandInteractionData, e *handler.CommandEvent) error {
	req, locale := requestAndLocale(e.Ctx)
	scope, err := managerScope(req)
	if err != nil {
		return err
	}

	subs, err := h.service.Subscriptions(e.Ctx, scope)
	if err != nil {
		return fmt.Errorf("list subscriptions: %w", err)
	}

	return reply(e.Ctx, req, renderSubscriptions(locale, subs))
}

func reply(ctx context.Context, req *router.Request, content string) error {
	return req.Ephemeral(ctx, discord.MessageCreate{Content: content}) //nolint:wrapcheck // the router reduces REST errors to status and code
}

func requestAndLocale(ctx context.Context) (*router.Request, copuchento.Locale) {
	req, found := router.FromContext(ctx)
	if !found {
		panic("copuchentocmd: command ran without a request")
	}

	locale := resolveLocale(req.Locale(), req.GuildLocale())
	req.SetLocale(string(locale))

	return req, locale
}

func managerScope(req *router.Request) (copuchento.GuildScope, error) {
	if !req.InGuild() {
		return copuchento.GuildScope{}, ErrGuildOnly
	}
	if !req.CanManageGuild() {
		return copuchento.GuildScope{}, copuchento.ErrForbidden
	}

	return copuchento.GuildScope{GuildID: req.GuildID().String(), CanManageGuild: true}, nil
}

// Options are the values of a command. An omitted option is empty; the module decides whether it
// was needed.
type Options struct {
	ChannelID string
	Topic     copuchento.Topic
	Locale    copuchento.Locale
}

// ParseOptions reads and validates the options of data. A channel must be a text channel that
// Discord resolved in the server of the interaction.
func ParseOptions(data discord.SlashCommandInteractionData) (Options, error) {
	var options Options

	rawChannel, hasChannel, channelErr := stringValue(data, optionChannel, discord.ApplicationCommandOptionTypeChannel)
	if hasChannel && channelErr == nil {
		options.ChannelID, channelErr = parseChannel(data, rawChannel)
	}

	rawTopic, hasTopic, topicErr := stringValue(data, optionTopic, discord.ApplicationCommandOptionTypeString)
	if hasTopic && topicErr == nil {
		options.Topic, topicErr = copuchento.ParseTopic(rawTopic)
	}

	rawLocale, hasLocale, localeErr := stringValue(data, optionLocale, discord.ApplicationCommandOptionTypeString)
	if hasLocale && localeErr == nil {
		options.Locale, localeErr = copuchento.ParseLocale(rawLocale)
	}

	err := errors.Join(channelErr, topicErr, localeErr)
	if err != nil {
		return Options{}, err //nolint:wrapcheck // joins this function's own errors
	}

	return options, nil
}

func stringValue(
	data discord.SlashCommandInteractionData, name string, want discord.ApplicationCommandOptionType,
) (string, bool, error) {
	option, isPresent := data.Option(name)
	if !isPresent {
		return "", false, nil
	}

	var value string
	err := json.Unmarshal(option.Value, &value)
	if err != nil || option.Type != want {
		return "", true, &copuchento.InputError{Field: name, Reason: "has the wrong type"}
	}

	return value, true, nil
}

func parseChannel(data discord.SlashCommandInteractionData, raw string) (string, error) {
	id, err := snowflake.Parse(raw)
	if err != nil {
		return "", ErrInvalidChannel
	}

	channel, isResolved := data.Resolved.Channels[id]
	isText := channel.Type == discord.ChannelTypeGuildText || channel.Type == discord.ChannelTypeGuildNews
	if !isResolved || !isText {
		return "", ErrInvalidChannel
	}

	return id.String(), nil
}
