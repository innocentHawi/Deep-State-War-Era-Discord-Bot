package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

// battleCommandGroup defines /deepstate battle report with a required battle link or ID.
func battleCommandGroup() *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{
		Type:        discordgo.ApplicationCommandOptionSubCommandGroup,
		Name:        "battle",
		Description: "View War Era battle statistics",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "report",
				Description: "Look up a battle and its participating countries",
				Options: []*discordgo.ApplicationCommandOption{
					// Accept a link or raw ID; parseWarEraBattleID validates it before API requests.
					{
						Type:        discordgo.ApplicationCommandOptionString,
						Name:        "battle",
						Description: "Paste a War Era battle link or battle ID",
						Required:    true,
						MaxLength:   300,
					},
				},
			},
		},
	}
}

// onBattleCommand checks configured battle access and returns a public battle report.
func onBattleCommand(
	session *discordgo.Session,
	event *discordgo.InteractionCreate,
	guildID string,
	api *warEraClient,
	battleAccess *battleAccessStore,
) {
	// Ignore other servers and events that are not slash commands.
	if event.GuildID != guildID || event.Type != discordgo.InteractionApplicationCommand {
		return
	}

	// Check the complete /deepstate battle report path before handling the interaction.
	data := event.ApplicationCommandData()
	if data.Name != "deepstate" || len(data.Options) != 1 {
		return
	}
	group := data.Options[0]
	if group.Name != "battle" || len(group.Options) != 1 || group.Options[0].Name != "report" {
		return
	}

	// Extract the submitted value and normalize it to a validated battle ID.
	var input string
	if option := group.Options[0].GetOption("battle"); option != nil {
		input, _ = option.Value.(string)
	}
	battleID, parseErr := parseWarEraBattleID(input)

	// Keep permission denials and validation errors private unless a valid report is authorized.
	response := &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: discordgo.MessageFlagsEphemeral,
		},
	}

	// Check access, API configuration, and input before contacting War Era.
	switch {
	// Allow members with the configured battle-access role or Administrator permission.
	case !battleAccess.allows(event.Member):
		response.Data.Content = "You need the configured battle-access role or Administrator permission to request battle reports."
	case api == nil:
		response.Data.Content = "War Era is unavailable. Set WARERA_API_KEY and restart the bot."
	case parseErr != nil:
		response.Data.Content = parseErr.Error()
	default:
		// Clear the ephemeral flag only for authorized, valid reports so channel readers can see them.
		response.Type = discordgo.InteractionResponseDeferredChannelMessageWithSource
		response.Data.Flags = 0
	}

	// Stop if acknowledgement fails or the request was rejected with an immediate reply.
	if err := session.InteractionRespond(event.Interaction, response); err != nil {
		log.Printf("Could not acknowledge battle report: %v", err)
		return
	}
	if response.Type != discordgo.InteractionResponseDeferredChannelMessageWithSource {
		return
	}

	// Give the complete report lookup a shared twenty-five-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	report, err := buildBattleReport(ctx, api, battleID)
	// Prevent report content from triggering mentions when editing the public reply.
	edit := &discordgo.WebhookEdit{
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}
	if err != nil {
		// Keep technical details in the logs and show the caller a simple retry message.
		log.Printf("Could not build battle report %s: %v", battleID, err)
		content := "Deep State couldn't retrieve that battle. Check the link and try again."
		edit.Content = &content
	} else {
		embeds := []*discordgo.MessageEmbed{report}
		edit.Embeds = &embeds
	}

	// Replace the deferred acknowledgement with the report embed or error message.
	if _, err := session.InteractionResponseEdit(event.Interaction, edit); err != nil {
		log.Printf("Could not send battle report: %v", err)
	}
}

// parseWarEraBattleID accepts a battle-page URL or a raw 24-character hexadecimal ID.
func parseWarEraBattleID(input string) (string, error) {
	battleID := strings.TrimSpace(input)

	if strings.Contains(battleID, "://") {
		// Accept only HTTPS links on the War Era app host, without embedded credentials.
		link, err := url.Parse(battleID)
		if err != nil || link.Scheme != "https" || link.Host != "app.warera.io" || link.User != nil {
			return "", fmt.Errorf("Use a battle link from https://app.warera.io/battle/ or a battle ID.")
		}

		// Require the path to contain exactly "battle" followed by an ID.
		parts := strings.Split(strings.Trim(link.Path, "/"), "/")
		if len(parts) != 2 || parts[0] != "battle" {
			return "", fmt.Errorf("Copy the link from a War Era battle page.")
		}
		// Only the ID is used for the API lookup; the submitted URL is not fetched.
		battleID = parts[1]
	}

	// Check both length and hexadecimal content, then return a consistent lowercase ID.
	if len(battleID) != 24 {
		return "", fmt.Errorf("A battle ID must contain 24 hexadecimal characters.")
	}
	if _, err := hex.DecodeString(battleID); err != nil {
		return "", fmt.Errorf("A battle ID must contain 24 hexadecimal characters.")
	}
	return strings.ToLower(battleID), nil
}

// buildBattleReport combines battle details and country names into a Discord embed.
func buildBattleReport(
	ctx context.Context,
	api *warEraClient,
	battleID string,
) (*discordgo.MessageEmbed, error) {
	// Fetch battle details first; either API failure prevents an incomplete report.
	battle, err := api.getBattle(ctx, battleID)
	if err != nil {
		return nil, err
	}

	// Resolve both country names using the same deadline as the battle lookup.
	countries, err := api.getCountries(ctx)
	if err != nil {
		return nil, err
	}

	// Fall back to country IDs when the country list does not contain a matching name.
	attackerName := battle.Attacker.Country
	defenderName := battle.Defender.Country

	for _, country := range countries {
		if country.ID == battle.Attacker.Country {
			attackerName = country.Name
		}
		if country.ID == battle.Defender.Country {
			defenderName = country.Name
		}
	}

	// Translate the API's active flag into a readable status.
	status := "Ended"
	if battle.IsActive {
		status = "Active"
	}

	// Link back to the battle and show each side's round wins and the victory target.
	// The timestamp records when this report was built, not when the battle began.
	report := &discordgo.MessageEmbed{
		Title:       fmt.Sprintf("%s vs %s", attackerName, defenderName),
		URL:         "https://app.warera.io/battle/" + battleID,
		Description: "Battle status · " + status,
		Fields: []*discordgo.MessageEmbedField{
			{
				Name: "Attacker",
				Value: fmt.Sprintf(
					"%s\nRound wins · %d",
					attackerName,
					battle.Attacker.WonRoundsCount,
				),
				Inline: true,
			},
			{
				Name: "Defender",
				Value: fmt.Sprintf(
					"%s\nRound wins · %d",
					defenderName,
					battle.Defender.WonRoundsCount,
				),
				Inline: true,
			},
		},
		Footer: &discordgo.MessageEmbedFooter{
			Text: fmt.Sprintf(
				"Snapshot · Round wins required · %d",
				battle.RoundsToWin,
			),
		},
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}

	// Active battles get a live-round snapshot; ended battles keep only the summary.
	// The helper adds an availability notice if the live lookup fails.
	if battle.IsActive {
		appendBattleRoundReport(
			ctx,
			api,
			battleID,
			report,
			attackerName,
			defenderName,
		)
	}

	return report, nil
}
