// Package copuchentocmd implements the /copucha and /copucha-config slash commands and renders the
// posts of El Copuchento in Chilean Spanish (es-CL) and English (en-US).
package copuchentocmd

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/disgoorg/disgo/discord"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
	"github.com/codigos-cruzados/chatisimo/internal/platform/i18n"
)

//go:embed catalog_es_cl.json
var rawCatalogESCL []byte

//go:embed catalog_en_us.json
var rawCatalogENUS []byte

type msgID string

const (
	textCmdCopucha     msgID = "cmd.copucha.desc"
	textCmdConfig      msgID = "cmd.config.desc"
	textCmdSubscribe   msgID = "cmd.config.subscribe.desc"
	textCmdUnsubscribe msgID = "cmd.config.unsubscribe.desc"
	textCmdList        msgID = "cmd.config.list.desc"

	textOptLatestTopic      msgID = "opt.latest_topic.desc"
	textOptChannel          msgID = "opt.channel.desc"
	textOptTopic            msgID = "opt.topic.desc"
	textOptUnsubscribeTopic msgID = "opt.unsubscribe_topic.desc"
	textOptLocale           msgID = "opt.locale.desc"

	textChoiceLocaleESCL msgID = "choice.locale.es_cl"
	textChoiceLocaleENUS msgID = "choice.locale.en_us"

	textSubscribed      msgID = "config.subscribed"
	textUnsubscribed    msgID = "config.unsubscribed"
	textUnsubscribedAll msgID = "config.unsubscribed_all"
	textListTitle       msgID = "config.list.title"
	textListEmpty       msgID = "config.list.empty"
	textLatestEmpty     msgID = "latest.empty"

	textFreeUntil   msgID = "post.free_until"
	textFree        msgID = "post.free"
	textDiscount    msgID = "post.discount"
	textVerdict     msgID = "post.verdict"
	textVerdictJoke msgID = "post.verdict_joke"

	textErrGuildOnly        msgID = "err.guild_only"
	textErrForbidden        msgID = "err.forbidden"
	textErrInvalidChannel   msgID = "err.invalid_channel"
	textErrInvalidInput     msgID = "err.invalid_input"
	textErrTopicUnavailable msgID = "err.topic_unavailable"
	textErrNotSubscribed    msgID = "err.not_subscribed"
)

func topicText(topic copuchento.Topic) msgID {
	return msgID("topic." + string(topic))
}

func verdictText(verdict copuchento.Verdict) msgID {
	return msgID("verdict." + string(verdict))
}

func jokeKindText(kind copuchento.JokeKind) msgID {
	return msgID("joke_kind." + string(kind))
}

var bundle = sync.OnceValue(func() *i18n.Bundle {
	es, err := i18n.ParseJSONCatalog(rawCatalogESCL)
	if err != nil {
		panic("copuchentocmd: invalid embedded es-CL catalog: " + err.Error())
	}

	en, err := i18n.ParseJSONCatalog(rawCatalogENUS)
	if err != nil {
		panic("copuchentocmd: invalid embedded en-US catalog: " + err.Error())
	}

	b, err := i18n.NewBundle(i18n.LocaleESCL, map[i18n.Locale]map[string]string{
		i18n.LocaleESCL: es,
		i18n.LocaleENUS: en,
	})
	if err != nil {
		panic("copuchentocmd: invalid i18n catalogs: " + err.Error())
	}

	return b
})

// resolveLocale returns the first Discord locale tag it supports, or es-CL.
func resolveLocale(tags ...string) copuchento.Locale {
	for _, tag := range tags {
		lower := strings.ToLower(tag)
		if strings.HasPrefix(lower, "es") {
			return copuchento.LocaleESCL
		}
		if strings.HasPrefix(lower, "en") {
			return copuchento.LocaleENUS
		}
	}

	return copuchento.LocaleESCL
}

func text(locale copuchento.Locale, id msgID, args ...any) string {
	catalog := bundle().Catalog(i18n.Locale(locale))
	if len(args) == 0 {
		return catalog.Get(string(id))
	}

	return catalog.Format(string(id), args...)
}

func localizations(id msgID) map[discord.Locale]string {
	return map[discord.Locale]string{
		discord.LocaleSpanishLATAM: text(copuchento.LocaleESCL, id),
		discord.LocaleSpanishES:    text(copuchento.LocaleESCL, id),
		discord.LocaleEnglishUS:    text(copuchento.LocaleENUS, id),
	}
}
