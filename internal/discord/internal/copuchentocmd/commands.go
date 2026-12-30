package copuchentocmd

import (
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/omit"

	"github.com/codigos-cruzados/chatisimo/internal/copuchento"
)

const (
	commandName       = "copucha"
	configCommandName = "copucha-config"

	subSubscribe   = "subscribe"
	subUnsubscribe = "unsubscribe"
	subList        = "list"

	pathLatest      = "/" + commandName
	pathSubscribe   = "/" + configCommandName + "/" + subSubscribe
	pathUnsubscribe = "/" + configCommandName + "/" + subUnsubscribe
	pathList        = "/" + configCommandName + "/" + subList

	optionChannel = "channel"
	optionTopic   = "topic"
	optionLocale  = "locale"
)

// Command builds /copucha, which shows the latest news.
func Command() discord.SlashCommandCreate {
	return discord.SlashCommandCreate{
		Name:                     commandName,
		Description:              text(copuchento.LocaleESCL, textCmdCopucha),
		DescriptionLocalizations: localizations(textCmdCopucha),
		Contexts:                 []discord.InteractionContextType{discord.InteractionContextTypeGuild},
		Options:                  []discord.ApplicationCommandOption{topicOption(textOptLatestTopic, false)},
	}
}

// ConfigCommand builds /copucha-config, limited to members who can manage the server.
func ConfigCommand() discord.SlashCommandCreate {
	return discord.SlashCommandCreate{
		Name:                     configCommandName,
		Description:              text(copuchento.LocaleESCL, textCmdConfig),
		DescriptionLocalizations: localizations(textCmdConfig),
		DefaultMemberPermissions: omit.NewPtr(discord.PermissionManageGuild),
		Contexts:                 []discord.InteractionContextType{discord.InteractionContextTypeGuild},
		Options: []discord.ApplicationCommandOption{
			discord.ApplicationCommandOptionSubCommand{
				Name:                     subSubscribe,
				Description:              text(copuchento.LocaleESCL, textCmdSubscribe),
				DescriptionLocalizations: localizations(textCmdSubscribe),
				Options: []discord.ApplicationCommandOption{
					channelOption(),
					topicOption(textOptTopic, true),
					localeOption(),
				},
			},
			discord.ApplicationCommandOptionSubCommand{
				Name:                     subUnsubscribe,
				Description:              text(copuchento.LocaleESCL, textCmdUnsubscribe),
				DescriptionLocalizations: localizations(textCmdUnsubscribe),
				Options: []discord.ApplicationCommandOption{
					channelOption(),
					topicOption(textOptUnsubscribeTopic, false),
				},
			},
			discord.ApplicationCommandOptionSubCommand{
				Name:                     subList,
				Description:              text(copuchento.LocaleESCL, textCmdList),
				DescriptionLocalizations: localizations(textCmdList),
			},
		},
	}
}

func channelOption() discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionChannel{
		Name:                     optionChannel,
		Description:              text(copuchento.LocaleESCL, textOptChannel),
		DescriptionLocalizations: localizations(textOptChannel),
		Required:                 true,
		ChannelTypes:             []discord.ChannelType{discord.ChannelTypeGuildText, discord.ChannelTypeGuildNews},
	}
}

func topicOption(description msgID, isRequired bool) discord.ApplicationCommandOption {
	topics := copuchento.Topics()
	choices := make([]discord.ApplicationCommandOptionChoiceString, 0, len(topics))
	for _, topic := range topics {
		choices = append(choices, choice(topicText(topic), string(topic)))
	}

	return discord.ApplicationCommandOptionString{
		Name:                     optionTopic,
		Description:              text(copuchento.LocaleESCL, description),
		DescriptionLocalizations: localizations(description),
		Required:                 isRequired,
		Choices:                  choices,
	}
}

func localeOption() discord.ApplicationCommandOption {
	return discord.ApplicationCommandOptionString{
		Name:                     optionLocale,
		Description:              text(copuchento.LocaleESCL, textOptLocale),
		DescriptionLocalizations: localizations(textOptLocale),
		Choices: []discord.ApplicationCommandOptionChoiceString{
			choice(textChoiceLocaleESCL, string(copuchento.LocaleESCL)),
			choice(textChoiceLocaleENUS, string(copuchento.LocaleENUS)),
		},
	}
}

func choice(label msgID, value string) discord.ApplicationCommandOptionChoiceString {
	return discord.ApplicationCommandOptionChoiceString{
		Name:              text(copuchento.LocaleESCL, label),
		NameLocalizations: localizations(label),
		Value:             value,
	}
}
