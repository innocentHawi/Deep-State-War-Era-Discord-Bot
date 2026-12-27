package main

import (
	"fmt"
	"log"
	"strings"

	"github.com/bwmarrin/discordgo"
)

// Prefix identifies select-menu interactions belonging to the help browser.
const deepStateHelpPrefix = "deepstate:help:"

// onDeepStateHelp opens private help or updates it when a category is selected.
func onDeepStateHelp(
	session *discordgo.Session,
	event *discordgo.InteractionCreate,
	guildID string,
	command *discordgo.ApplicationCommand,
	battleAccess *battleAccessStore,
) {
	// Ignore interactions from servers other than the configured server.
	if event.GuildID != guildID {
		return
	}

	var commandID, selected string
	responseType := discordgo.InteractionResponseChannelMessageWithSource

	switch event.Type {
	case discordgo.InteractionApplicationCommand:
		// Accept only /deepstate help and keep its registered ID for command links.
		data := event.ApplicationCommandData()
		if data.Name != command.Name || len(data.Options) != 1 || data.Options[0].Name != "help" {
			return
		}
		commandID = data.ID

	case discordgo.InteractionMessageComponent:
		// The menu's custom ID carries the command ID; its value identifies the category.
		data := event.MessageComponentData()
		id, ok := strings.CutPrefix(data.CustomID, deepStateHelpPrefix)
		if !ok || id == "" || len(data.Values) != 1 {
			return
		}
		commandID, selected = id, data.Values[0]
		// Update the existing help message instead of creating a second reply.
		responseType = discordgo.InteractionResponseUpdateMessage

	default:
		return
	}

	// Recheck permissions for both the initial command and later menu selections.
	reply := &discordgo.InteractionResponseData{
		Content: "You need a permitted Deep State role to open this help.",
	}

	// Determine category access separately so battle-role members can browse battle help.
	admin := isBattleAdministrator(event.Member)
	canManage := event.Member != nil &&
		event.Member.Permissions&int64(
			discordgo.PermissionManageGuild|discordgo.PermissionAdministrator,
		) != 0
	canBattle := battleAccess.allows(event.Member)

	if canManage || canBattle {
		reply = deepStateHelpPage(
			command, commandID, selected, admin, canManage,
		)
	}
	if responseType == discordgo.InteractionResponseChannelMessageWithSource {
		// The initial reply is private; menu updates operate on that same private message.
		reply.Flags = discordgo.MessageFlagsEphemeral
	}

	if err := session.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: responseType,
		Data: reply,
	}); err != nil {
		log.Printf("Could not respond to Deep State help: %v", err)
	}
}

// deepStateHelpPage builds category choices and links from the shared command definition.
func deepStateHelpPage(
	command *discordgo.ApplicationCommand,
	commandID, selected string,
	admin, canManage bool,
) *discordgo.InteractionResponseData {
	// Use readable category labels, falling back to the group's name for new groups.
	labels := map[string]string{
		"text":      "Message text",
		"media":     "Welcome artwork",
		"roles":     "Join roles",
		"battle":    "Battle settings",
		"feed":      "War Era feed",
		"unit":      "Military units",
		"reception": "Reception",
		"embassy":   "Embassies",
		"citizen":   "Citizen admission",
	}

	page := &discordgo.MessageEmbed{
		Title:       "Deep State commands",
		Description: "Choose a category below.",
	}

	var options []discordgo.SelectMenuOption
	for _, group := range command.Options {
		// Only groups become categories; the standalone help subcommand is skipped.
		if group.Type != discordgo.ApplicationCommandOptionSubCommandGroup {
			continue
		}
		// Show categories according to management permissions; battle, feed, and unit settings require Administrator.
		switch group.Name {
		case "text":
			if !canManage {
				continue
			}
		case "media", "roles":
			if !admin {
				continue
			}
		// Reception panel and embassy management are available only to administrators.
		case "battle", "feed", "unit", "reception", "embassy":
			if !admin {
				continue
			}
		default:
			if !admin {
				continue
			}
		}

		label := labels[group.Name]
		if label == "" {
			label = group.Name
		}
		options = append(options, discordgo.SelectMenuOption{
			Label:       label,
			Value:       group.Name,
			Description: group.Description,
			Default:     group.Name == selected,
		})

		if group.Name == selected {
			// Discord command mentions create clickable links using the registered command ID.
			var links strings.Builder
			for _, action := range group.Options {
				fmt.Fprintf(&links, "- </%s %s %s:%s>\n", command.Name, group.Name, action.Name, commandID)
			}
			page.Title = label
			page.Description = links.String()
		}
	}

	// Return the category embed with a menu that allows one category selection at a time.
	return &discordgo.InteractionResponseData{
		Embeds: []*discordgo.MessageEmbed{page},
		Components: []discordgo.MessageComponent{
			discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.SelectMenu{
						MenuType:    discordgo.StringSelectMenu,
						CustomID:    deepStateHelpPrefix + commandID,
						Placeholder: "Choose a category",
						MaxValues:   1,
						Options:     options,
					},
				},
			},
		},
	}
}
