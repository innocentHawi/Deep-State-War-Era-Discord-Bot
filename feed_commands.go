package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Kenya is the default tracked country when the server has no saved settings row.
const kenyaFeedCountryID = "6813b6d546e731854c7ac86e"

// Serialize command changes so two admins cannot overwrite each other's edits.
var feedSettingsMu sync.Mutex

// loadFeedCountries reads the server's tracked-country IDs from its feed settings row.
func (a *appwriteArtwork) loadFeedCountries(
	ctx context.Context, guildID string,
) ([]string, error) {
	value, err := a.feedState(ctx, feedRowID("settings", guildID, "countries"))
	if err != nil {
		return nil, err
	}
	if value == "" {
		// Missing settings use the default; a saved empty JSON array remains an empty list.
		return []string{kenyaFeedCountryID}, nil
	}

	// The row's value stores the country-ID list as JSON text.
	var ids []string
	if err := json.Unmarshal([]byte(value), &ids); err != nil {
		return nil, fmt.Errorf("decode tracked countries: %w", err)
	}
	return ids, nil
}

// feedCommandGroup defines /deepstate feed list, add, and remove.
func feedCommandGroup() *discordgo.ApplicationCommandOption {
	group := &discordgo.ApplicationCommandOption{
		Type:        discordgo.ApplicationCommandOptionSubCommandGroup,
		Name:        "feed",
		Description: "Manage countries tracked in the War Era feed",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "list",
				Description: "List the countries tracked by the feed",
			},
		},
	}

	// Add and remove share the same required country input definition.
	for _, action := range []struct{ name, description string }{
		{"add", "Track a country in the feed"},
		{"remove", "Stop tracking a country in the feed"},
	} {
		group.Options = append(group.Options, &discordgo.ApplicationCommandOption{
			Type:        discordgo.ApplicationCommandOptionSubCommand,
			Name:        action.name,
			Description: action.description,
			Options: []*discordgo.ApplicationCommandOption{
				{
					Type:        discordgo.ApplicationCommandOptionString,
					Name:        "country",
					Description: "Country name, code, or War Era ID",
					Required:    true,
				},
			},
		})
	}
	return group
}

// onFeedCommand handles administrator-only feed settings and replies privately.
func onFeedCommand(
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
	guildID string,
	api *warEraClient,
	store *appwriteArtwork,
) {
	// Ignore other servers and interactions that are not application commands.
	if event.GuildID != guildID ||
		event.Type != discordgo.InteractionApplicationCommand {
		return
	}

	// Match the /deepstate feed group before processing its selected action.
	data := event.ApplicationCommandData()
	if data.Name != "deepstate" || len(data.Options) != 1 {
		return
	}
	group := data.Options[0]
	if group.Name != "feed" || len(group.Options) != 1 {
		return
	}

	// Reject unauthorized requests before fetching or changing settings.
	if !isBattleAdministrator(event.Member) {
		if err := s.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{
				Content: "You need Administrator permission to manage the feed.",
				Flags:   discordgo.MessageFlagsEphemeral,
			},
		}); err != nil {
			log.Printf("Could not respond to feed command: %v", err)
		}
		return
	}

	// Acknowledge privately before network requests so Discord does not wait for Appwrite.
	if err := s.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral},
	}); err != nil {
		log.Printf("Could not acknowledge feed command: %v", err)
		return
	}

	// Bound the complete command operation with a thirty-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	reply := "Feed settings require War Era and Appwrite to be configured."
	if api != nil && store != nil {
		var err error
		reply, err = updateFeedCountries(ctx, api, store, guildID, group.Options[0])
		if err != nil {
			// Keep technical error details in logs and give the administrator a simple failure message.
			log.Printf("Feed command failed: %v", err)
			reply = "Deep State couldn't complete that feed command. Check the bot logs."
		}
	}

	// Fill in the original private reply and prevent country names from triggering mentions.
	if _, err := s.InteractionResponseEdit(event.Interaction, &discordgo.WebhookEdit{
		Content:         &reply,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}); err != nil {
		log.Printf("Could not edit feed command reply: %v", err)
	}
}

// updateFeedCountries lists or edits the server's tracked countries using the War Era directory.
func updateFeedCountries(
	ctx context.Context,
	api *warEraClient,
	store *appwriteArtwork,
	guildID string,
	action *discordgo.ApplicationCommandInteractionDataOption,
) (string, error) {
	countries, err := api.getCountries(ctx)
	if err != nil {
		return "", err
	}

	// Serialize the read-modify-save sequence within this process to avoid losing admin edits.
	feedSettingsMu.Lock()
	defer feedSettingsMu.Unlock()

	ids, err := store.loadFeedCountries(ctx, guildID)
	if err != nil {
		return "", err
	}

	if action.Name == "list" {
		// Resolve saved IDs to readable names, falling back to IDs for missing directory entries.
		if len(ids) == 0 {
			return "No countries are tracked. Use `/deepstate feed add` to add one.", nil
		}
		names := make(map[string]string, len(countries))
		for _, country := range countries {
			names[country.ID] = country.Name
		}
		var reply strings.Builder
		reply.WriteString("**Tracked countries**")
		for i, id := range ids {
			name := names[id]
			if name == "" {
				name = id
			}
			if reply.Len()+len(name) > 1900 {
				// Leave room below Discord's message limit and summarize entries that do not fit.
				fmt.Fprintf(&reply, "\n… and %d more.", len(ids)-i)
				break
			}
			reply.WriteString("\n• " + name)
		}
		return reply.String(), nil
	}

	// Changes require exactly one string input before attempting country resolution.
	if len(action.Options) != 1 ||
		action.Options[0].Type != discordgo.ApplicationCommandOptionString {
		return "Enter a country name, code, or War Era ID.", nil
	}

	// Match full names and codes without case sensitivity; IDs must match exactly.
	input := strings.TrimSpace(action.Options[0].StringValue())
	var id, name string
	for _, country := range countries {
		if input != "" && (strings.EqualFold(input, country.Name) ||
			strings.EqualFold(input, country.Code) || input == country.ID) {
			id, name = country.ID, country.Name
			break
		}
	}

	// Allow removal by ID even if War Era drops the country from its directory.
	if id == "" && action.Name == "remove" && slices.Contains(ids, input) {
		id, name = input, input
	}
	if id == "" {
		return "Country not found. Try its exact name, code, or War Era ID.", nil
	}

	// Leave settings unchanged when adding an existing country or removing an untracked one.
	var reply string
	switch action.Name {
	case "add":
		if slices.Contains(ids, id) {
			return name + " is already tracked.", nil
		}
		ids = append(ids, id)
		reply = "Now tracking " + name + ". The feed will pick it up on the next check."
	case "remove":
		index := slices.Index(ids, id)
		if index < 0 {
			return name + " isn't tracked.", nil
		}
		ids = slices.Delete(ids, index, index+1)
		reply = "Stopped tracking " + name + "."
	default:
		return "Unknown feed action.", nil
	}

	// Encode the updated list for storage in the settings row's string value.
	value, err := json.Marshal(ids)
	if err != nil {
		return "", err
	}
	if len(value) > 4096 {
		// Reject a list larger than the allowed stored value before sending it to Appwrite.
		return "The tracked-country list is full.", nil
	}
	// Persist the change before reporting success; the feed reads it on a later poll.
	if err := store.saveFeedState(
		ctx, feedRowID("settings", guildID, "countries"), string(value),
	); err != nil {
		return "", err
	}
	return reply, nil
}
