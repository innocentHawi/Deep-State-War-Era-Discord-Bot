package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// registeredUnit stores the verified War Era ID and the name saved at registration.
type registeredUnit struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Serialize changes to the saved list within this bot process.
var unitRegistryMu sync.Mutex

// loadRegisteredUnits reads this server's JSON unit list from the shared settings table.
// A missing row means no units are registered.
func (a *appwriteArtwork) loadRegisteredUnits(ctx context.Context, guildID string) ([]registeredUnit, error) {
	value, err := a.feedState(ctx, feedRowID("settings", guildID, "units"))
	if err != nil || value == "" {
		return nil, err
	}

	var units []registeredUnit
	if err := json.Unmarshal([]byte(value), &units); err != nil {
		return nil, fmt.Errorf("decode registered units: %w", err)
	}
	return units, nil
}

// unitSettingsCommandGroup defines /deepstate unit add, list, and remove.
func unitSettingsCommandGroup() *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{
		Type:        discordgo.ApplicationCommandOptionSubCommandGroup,
		Name:        "unit",
		Description: "Manage registered War Era military units",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "add",
				Description: "Register a military unit",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Type:        discordgo.ApplicationCommandOptionString,
						Name:        "mu_id",
						Description: "The ID from the unit's War Era profile",
						Required:    true,
					},
				},
			},
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "list",
				Description: "List registered military units",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Type:        discordgo.ApplicationCommandOptionInteger,
						Name:        "page",
						Description: "Page number",
						MinValue:    unitPageMinimum(),
					},
				},
			},
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "remove",
				Description: "Remove a registered military unit",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Type:        discordgo.ApplicationCommandOptionString,
						Name:        "unit",
						Description: "The unit's saved name or War Era ID",
						Required:    true,
					},
				},
			},
		},
	}
}

// unitPageMinimum supplies the pointer required by Discord's numeric option definition.
func unitPageMinimum() *float64 {
	minimum := float64(1)
	return &minimum
}

// onUnitSettingsCommand checks administrator access and sends a private settings reply.
func onUnitSettingsCommand(
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
	guildID string,
	api *warEraClient,
	store *appwriteArtwork,
) {
	// Ignore other servers and interactions outside the /deepstate unit command group.
	if event.GuildID != guildID || event.Type != discordgo.InteractionApplicationCommand {
		return
	}

	data := event.ApplicationCommandData()
	if data.Name != "deepstate" || len(data.Options) != 1 {
		return
	}
	group := data.Options[0]
	if group.Name != "unit" || len(group.Options) != 1 {
		return
	}

	// Defer authorized requests before network work; send denials immediately and privately.
	response := &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral},
	}
	admin := isBattleAdministrator(event.Member)
	if !admin {
		response.Type = discordgo.InteractionResponseChannelMessageWithSource
		response.Data.Content = "You need Administrator permission to manage military units."
	}
	if err := s.InteractionRespond(event.Interaction, response); err != nil {
		log.Printf("Could not acknowledge unit settings command: %v", err)
		return
	}
	if !admin {
		return
	}

	// Bound the complete settings operation with a thirty-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	reply := "Military unit settings require Appwrite to be configured."
	if store != nil {
		var err error
		reply, err = updateRegisteredUnits(ctx, api, store, guildID, group.Options[0])
		if err != nil {
			log.Printf("Unit settings command failed: %v", err)
			reply = "Deep State couldn't complete that unit command. Check the bot logs."
		}
	}

	// Fill in the original private reply and prevent saved names from triggering mentions.
	if _, err := s.InteractionResponseEdit(event.Interaction, &discordgo.WebhookEdit{
		Content:         &reply,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}); err != nil {
		log.Printf("Could not edit unit settings reply: %v", err)
	}
}

// updateRegisteredUnits lists saved units or validates and persists an add/remove operation.
func updateRegisteredUnits(
	ctx context.Context,
	api *warEraClient,
	store *appwriteArtwork,
	guildID string,
	action *discordgo.ApplicationCommandInteractionDataOption,
) (string, error) {
	// Listing uses Appwrite only and defaults to the first page.
	if action.Name == "list" {
		units, err := store.loadRegisteredUnits(ctx, guildID)
		if err != nil {
			return "", err
		}
		page := int64(1)
		if len(action.Options) == 1 {
			page = action.Options[0].IntValue()
		}
		return formatRegisteredUnits(units, page), nil
	}

	if len(action.Options) != 1 ||
		action.Options[0].Type != discordgo.ApplicationCommandOptionString {
		return "Enter a military unit name or ID.", nil
	}
	input := strings.TrimSpace(action.Options[0].StringValue())

	var added registeredUnit
	if action.Name == "add" {
		// Validate the ID and verify the roster with War Era before changing saved settings.
		id := strings.ToLower(input)
		if _, err := hex.DecodeString(id); len(id) != 24 || err != nil {
			return "Enter the 24-character ID from the unit's War Era profile.", nil
		}
		if api == nil {
			return "Adding military units requires the War Era API key.", nil
		}
		unit, err := api.getUnit(ctx, id)
		if err != nil {
			return "", fmt.Errorf("look up military unit %s: %w", id, err)
		}
		name := strings.TrimSpace(unit.Name)
		if unit.ID != id || name == "" {
			return "War Era didn't return a military unit for that ID.", nil
		}
		added = registeredUnit{ID: id, Name: name}
	}

	// Protect the read-modify-save sequence so concurrent edits in this process cannot overwrite each other.
	unitRegistryMu.Lock()
	defer unitRegistryMu.Unlock()

	units, err := store.loadRegisteredUnits(ctx, guildID)
	if err != nil {
		return "", err
	}

	var reply string
	switch action.Name {
	case "add":
		// Unit IDs are unique even if several units share a name.
		for _, unit := range units {
			if unit.ID == added.ID {
				return displayRegisteredUnitName(unit.Name) + " is already registered.", nil
			}
		}
		units = append(units, added)
		reply = "Registered " + displayRegisteredUnitName(added.Name) + "."
	case "remove":
		// Prefer an ID match; a name match is accepted only when it identifies one saved unit.
		index := slices.IndexFunc(units, func(unit registeredUnit) bool {
			return strings.EqualFold(unit.ID, input)
		})
		if index == -1 {
			for i, unit := range units {
				if !strings.EqualFold(unit.Name, input) {
					continue
				}
				if index != -1 {
					return "More than one unit has that name. Use the ID from `/deepstate unit list`.", nil
				}
				index = i
			}
		}
		if index == -1 {
			return "That military unit isn't registered on this server.", nil
		}
		reply = "Removed " + displayRegisteredUnitName(units[index].Name) + "."
		units = slices.Delete(units, index, index+1)
	default:
		return "Unknown military unit command.", nil
	}

	// Store the list as JSON text, rejecting values beyond the settings field's size limit.
	value, err := json.Marshal(units)
	if err != nil {
		return "", err
	}
	if len(value) > 4096 {
		return "The saved military unit list is full.", nil
	}
	if err := store.saveFeedState(ctx, feedRowID("settings", guildID, "units"), string(value)); err != nil {
		return "", err
	}
	return reply, nil
}

// formatRegisteredUnits returns ten units per page and validates the requested page number.
func formatRegisteredUnits(units []registeredUnit, page int64) string {
	if len(units) == 0 {
		return "No military units are registered. Use `/deepstate unit add` to add one."
	}

	const pageSize = 10
	// Round up to include a final partially filled page.
	pages := (len(units) + pageSize - 1) / pageSize
	if page < 1 || page > int64(pages) {
		return fmt.Sprintf("Choose a page from 1 to %d.", pages)
	}

	start := (int(page) - 1) * pageSize
	end := min(start+pageSize, len(units))
	var reply strings.Builder
	fmt.Fprintf(&reply, "**Registered military units (%d)** · Page %d/%d", len(units), page, pages)
	for _, unit := range units[start:end] {
		fmt.Fprintf(&reply, "\n• %s · `%s`", displayRegisteredUnitName(unit.Name), unit.ID)
	}
	return reply.String()
}

// displayRegisteredUnitName normalizes whitespace, limits names to 64 runes, and escapes Markdown characters.
func displayRegisteredUnitName(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	characters := []rune(name)
	if len(characters) > 64 {
		name = string(characters[:63]) + "…"
	}
	return strings.NewReplacer(
		"\\", "\\\\", "*", "\\*", "_", "\\_", "`", "\\`",
		"~", "\\~", "|", "\\|", "<", "\\<", "[", "\\[",
	).Replace(name)
}
