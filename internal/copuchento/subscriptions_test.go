package copuchento_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
)

func TestSubscriptionsBelongToTheirServerAndChannel(t *testing.T) {
	h := newHarness(t)
	other := copuchento.GuildScope{GuildID: otherGuildID, CanManageGuild: true}

	saved, err := h.Subscribe(t.Context(), manager, copuchento.Subscription{ChannelID: channelID, Topic: copuchento.TopicAI})
	if err != nil || saved.Locale != copuchento.LocaleESCL {
		t.Fatalf("Subscribe = %+v, %v, want Chilean Spanish by default", saved, err)
	}
	h.subscribe(t, otherChannel, copuchento.TopicGaming)
	_, err = h.Subscribe(t.Context(), manager, copuchento.Subscription{
		ChannelID: channelID, Topic: copuchento.TopicAI, Locale: copuchento.LocaleENUS,
	})
	if err != nil {
		t.Fatalf("Subscribe again: %v", err)
	}

	got, err := h.Subscriptions(t.Context(), manager)
	want := []copuchento.Subscription{
		{ChannelID: channelID, Topic: copuchento.TopicAI, Locale: copuchento.LocaleENUS},
		{ChannelID: otherChannel, Topic: copuchento.TopicGaming, Locale: copuchento.LocaleESCL},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Subscriptions = %+v, %v, want %+v", got, err, want)
	}

	foreign, err := h.Subscriptions(t.Context(), other)
	if err != nil || len(foreign) != 0 {
		t.Errorf("another server sees %+v, %v", foreign, err)
	}
	err = h.Unsubscribe(t.Context(), other, channelID, copuchento.TopicAI)
	if !errors.Is(err, copuchento.ErrNotSubscribed) {
		t.Errorf("Unsubscribe from another server = %v, want ErrNotSubscribed", err)
	}
}

func TestUnsubscribeRemovesOneTopicOrAll(t *testing.T) {
	h := newHarness(t)
	h.subscribe(t, channelID, copuchento.TopicAI)
	h.subscribe(t, channelID, copuchento.TopicGaming)
	h.subscribe(t, channelID, copuchento.TopicDeals)

	err := h.Unsubscribe(t.Context(), manager, channelID, copuchento.TopicAI)
	if err != nil {
		t.Fatalf("Unsubscribe one: %v", err)
	}
	subs, err := h.Subscriptions(t.Context(), manager)
	if err != nil || len(subs) != 2 {
		t.Fatalf("Subscriptions = %+v, %v, want the 2 others", subs, err)
	}

	err = h.Unsubscribe(t.Context(), manager, channelID, "")
	if err != nil {
		t.Fatalf("Unsubscribe all: %v", err)
	}
	subs, err = h.Subscriptions(t.Context(), manager)
	if err != nil || len(subs) != 0 {
		t.Errorf("Subscriptions = %+v, %v, want none", subs, err)
	}
	err = h.Unsubscribe(t.Context(), manager, channelID, "")
	if !errors.Is(err, copuchento.ErrNotSubscribed) {
		t.Errorf("Unsubscribe nothing = %v, want ErrNotSubscribed", err)
	}
}

func TestConfigurationNeedsPermission(t *testing.T) {
	h := newHarness(t)
	h.subscribe(t, channelID, copuchento.TopicAI)

	_, subscribeErr := h.Subscribe(t.Context(), member, copuchento.Subscription{ChannelID: channelID, Topic: copuchento.TopicGaming})
	unsubscribeErr := h.Unsubscribe(t.Context(), member, channelID, copuchento.TopicAI)
	_, listErr := h.Subscriptions(t.Context(), member)

	for name, err := range map[string]error{"subscribe": subscribeErr, "unsubscribe": unsubscribeErr, "list": listErr} {
		if !errors.Is(err, copuchento.ErrForbidden) {
			t.Errorf("%s = %v, want ErrForbidden", name, err)
		}
	}

	subs, err := h.Subscriptions(t.Context(), manager)
	if err != nil || len(subs) != 1 || subs[0].Topic != copuchento.TopicAI {
		t.Errorf("Subscriptions = %+v, %v, want them unchanged", subs, err)
	}
}

func TestInvalidInputIsRejected(t *testing.T) {
	h := newHarness(t)

	for name, sub := range map[string]copuchento.Subscription{
		"no channel":      {Topic: copuchento.TopicAI},
		"channel text":    {ChannelID: "1; DROP TABLE copuchento.item", Topic: copuchento.TopicAI},
		"channel zero":    {ChannelID: "0", Topic: copuchento.TopicAI},
		"padded channel":  {ChannelID: "0" + channelID, Topic: copuchento.TopicAI},
		"no topic":        {ChannelID: channelID},
		"unknown topic":   {ChannelID: channelID, Topic: "farandula"},
		"unknown locale":  {ChannelID: channelID, Topic: copuchento.TopicAI, Locale: "fr-FR"},
		"very long topic": {ChannelID: channelID, Topic: copuchento.Topic(strings.Repeat("ia", 10000))},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := h.Subscribe(t.Context(), manager, sub)
			if !errors.Is(err, copuchento.ErrInvalidInput) {
				t.Errorf("Subscribe = %v, want ErrInvalidInput", err)
			}
		})
	}

	_, err := h.Subscribe(t.Context(), copuchento.GuildScope{GuildID: "x", CanManageGuild: true},
		copuchento.Subscription{ChannelID: channelID, Topic: copuchento.TopicAI})
	if !errors.Is(err, copuchento.ErrInvalidInput) {
		t.Errorf("Subscribe in an invalid server = %v, want ErrInvalidInput", err)
	}
	err = h.Unsubscribe(t.Context(), manager, channelID, "farandula")
	if !errors.Is(err, copuchento.ErrInvalidInput) {
		t.Errorf("Unsubscribe an unknown topic = %v, want ErrInvalidInput", err)
	}
	_, err = h.Latest(t.Context(), copuchento.LatestQuery{GuildID: guildID, ChannelID: channelID, Topic: "farandula"})
	if !errors.Is(err, copuchento.ErrInvalidInput) {
		t.Errorf("Latest of an unknown topic = %v, want ErrInvalidInput", err)
	}
}

func TestNewReportsEveryMissingDependency(t *testing.T) {
	_, err := copuchento.New(copuchento.Deps{TickInterval: -1})
	if !errors.Is(err, copuchento.ErrInvalidInput) {
		t.Fatalf("New = %v, want ErrInvalidInput", err)
	}
	for _, field := range []string{"Pool", "Settings", "Clock", "Sender", "Logger", "TickInterval"} {
		if !strings.Contains(err.Error(), "deps."+field) {
			t.Errorf("error %q does not name %s", err, field)
		}
	}
}
