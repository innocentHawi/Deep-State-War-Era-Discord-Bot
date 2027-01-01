package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// receptionEmbassy stores one server-and-country mapping to its Discord embassy channel.
type receptionEmbassy struct {
	GuildID   string `json:"guild_id"`
	CountryID string `json:"country_id"`
	ChannelID string `json:"channel_id"`
	// Track opening announcements only for channels created by Deep State.
	CreatedByBot      bool   `json:"created_by_bot,omitempty"`
	AnnouncementState string `json:"announcement_state,omitempty"`
	AnnouncementID    string `json:"announcement_id,omitempty"`
}

// embassyCommandGroup defines registration and member-access commands under /deepstate embassy.
func embassyCommandGroup() *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{
		Type:        discordgo.ApplicationCommandOptionSubCommandGroup,
		Name:        "embassy",
		Description: "Manage embassy channels and delegate access",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "register",
				Description: "Register an existing country embassy",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Type:        discordgo.ApplicationCommandOptionString,
						Name:        "country",
						Description: "Country name, code, or War Era ID",
						Required:    true,
					},
					{
						Type:        discordgo.ApplicationCommandOptionChannel,
						Name:        "channel",
						Description: "Existing embassy channel",
						Required:    true,
						ChannelTypes: []discordgo.ChannelType{
							discordgo.ChannelTypeGuildText,
						},
					},
				},
			},
			// Reuse the required member option for explicit staff approval and revocation.
			embassyMemberCommand(
				"admit",
				"Approve embassy access for a verified foreign player",
			),
			embassyMemberCommand(
				"revoke",
				"Revoke a member's saved embassy admission",
			),
		},
	}
}

// handleEmbassyRegistration routes registration commands after the shared reception server/member checks.
// It returns true when the interaction belongs to this command, including denied requests.
func (r *receptionService) handleEmbassyRegistration(
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
) bool {
	if event.Type != discordgo.InteractionApplicationCommand {
		return false
	}
	data := event.ApplicationCommandData()
	if data.Name != "deepstate" || len(data.Options) != 1 {
		return false
	}
	group := data.Options[0]
	if group.Name != "embassy" || len(group.Options) != 1 ||
		group.Options[0].Name != "register" {
		return false
	}

	// Acknowledge privately before network operations; the result remains private to the caller.
	if err := s.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: discordgo.MessageFlagsEphemeral,
		},
	}); err != nil {
		log.Printf("Could not acknowledge embassy registration: %v", err)
		return true
	}

	// Bound the registration and its reply with a forty-five-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	reply := "Administrator permission is required to register embassies."
	// Only administrators may register existing embassy channels.
	if isBattleAdministrator(event.Member) {
		var countryInput, channelID string
		for _, option := range group.Options[0].Options {
			switch option.Name {
			case "country":
				countryInput = strings.TrimSpace(option.StringValue())
			case "channel":
				channelID, _ = option.Value.(string)
			}
		}
		var err error
		reply, err = r.registerEmbassy(ctx, s, countryInput, channelID)
		if err != nil {
			log.Printf("Embassy registration failed: %v", err)
			reply = "Embassy registration couldn't finish. " + err.Error()
		}
	}

	// Fill in the private reply without triggering mentions from the country name.
	if _, err := s.InteractionResponseEdit(event.Interaction, &discordgo.WebhookEdit{
		Content:         &reply,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("Could not edit embassy registration reply: %v", err)
	}
	return true
}

// registerEmbassy validates an existing channel and saves its country mapping without changing its permissions.
func (r *receptionService) registerEmbassy(
	ctx context.Context,
	s *discordgo.Session,
	input, channelID string,
) (string, error) {
	if r.store == nil || r.api == nil {
		return "", fmt.Errorf("configure Appwrite and War Era first")
	}

	// Require configured connections and explicitly enabled embassy settings.
	settings, err := r.store.loadReceptionSettings(ctx, r.guildID)
	if err != nil {
		return "", err
	}
	if !settings.EmbassyEnabled {
		return "", fmt.Errorf("enable embassies in reception settings")
	}

	countries, err := r.api.getCountries(ctx)
	if err != nil {
		return "", err
	}
	// Resolve a complete country name or code without case sensitivity, or match its exact ID.
	var country warEraCountry
	for _, candidate := range countries {
		if strings.EqualFold(input, candidate.Name) ||
			strings.EqualFold(input, candidate.Code) ||
			input == candidate.ID {
			country = candidate
			break
		}
	}
	if country.ID == "" {
		return "", fmt.Errorf("country not found")
	}

	// Serialize local registration operations for this country.
	value, _ := r.locks.LoadOrStore("embassy:"+country.ID, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	// Validate category, default roles, and bot hierarchy before inspecting the existing channel.
	if _, err := r.embassyTemplate(ctx, s, settings, country); err != nil {
		return "", err
	}
	channel, err := s.Channel(channelID, discordgo.WithContext(ctx))
	if err != nil {
		return "", err
	}
	if err := r.validateEmbassyChannel(settings, channel); err != nil {
		return "", err
	}

	// Reject mismatched or conflicting mappings instead of silently assigning another channel.
	rowID := feedRowID("embassy-country", r.guildID, country.ID)
	var previous receptionEmbassy
	found, err := r.store.readEmbassyState(ctx, rowID, &previous)
	if err != nil {
		return "", err
	}
	if found && (previous.GuildID != r.guildID || previous.CountryID != country.ID) {
		return "", fmt.Errorf("saved embassy record has mismatched country details")
	}
	if found && previous.ChannelID != "" && previous.ChannelID != channel.ID {
		return "", fmt.Errorf("that country already has a different registered embassy")
	}

	// Preserve announcement state when registering or recovering a channel.
	record := previous
	record.GuildID = r.guildID
	record.CountryID = country.ID
	record.ChannelID = channel.ID
	if _, err := r.store.writeEmbassyState(ctx, rowID, record, false); err != nil {
		return "", err
	}
	return fmt.Sprintf(
		"Registered %s embassy as <#%s>.",
		displayRegisteredUnitName(country.Name), channel.ID,
	), nil
}

// validateEmbassyChannel permits embassy-specific guest roles
// while keeping the embassy private.
func (r *receptionService) validateEmbassyChannel(
	settings *receptionSettings,
	channel *discordgo.Channel,
) error {
	// Require an existing text channel in this server's configured embassy category.
	if channel == nil ||
		channel.GuildID != r.guildID ||
		channel.Type != discordgo.ChannelTypeGuildText ||
		channel.ParentID != settings.EmbassyCategoryID {
		return fmt.Errorf(
			"select a text channel inside the configured embassy category",
		)
	}

	hidden := false

	for _, overwrite := range channel.PermissionOverwrites {
		if overwrite.Type != discordgo.PermissionOverwriteTypeRole {
			continue
		}

		canView := overwrite.Allow&
			discordgo.PermissionViewChannel != 0

		// @everyone must explicitly deny visibility and must not explicitly allow it.
		if overwrite.ID == r.guildID {
			if canView {
				return fmt.Errorf(
					"everyone must not have View Channel allowed",
				)
			}
			hidden = overwrite.Deny&
				discordgo.PermissionViewChannel != 0
			continue
		}

		// Shared onboarding roles must not expose an embassy.
		if canView &&
			(overwrite.ID == settings.DiplomatRoleID ||
				overwrite.ID == settings.UnverifiedRoleID) {
			return fmt.Errorf(
				"role %s must not have View Channel allowed; use individual embassy access",
				overwrite.ID,
			)
		}

		// Other role and member overrides remain unchanged.
	}

	if !hidden {
		return fmt.Errorf(
			"deny everyone View Channel on the embassy",
		)
	}

	return nil
}

// getOrCreateEmbassy reuses a mapping or recovery marker before reserving and creating a new embassy.
func (r *receptionService) getOrCreateEmbassy(
	ctx context.Context,
	s *discordgo.Session,
	settings *receptionSettings,
	country warEraCountry,
) (*discordgo.Channel, error) {
	// Build and validate the private template even when an existing embassy may be reused.
	template, err := r.embassyTemplate(ctx, s, settings, country)
	if err != nil {
		return nil, err
	}

	rowID := feedRowID("embassy-country", r.guildID, country.ID)
	record := receptionEmbassy{GuildID: r.guildID, CountryID: country.ID}
	found, err := r.store.readEmbassyState(ctx, rowID, &record)
	if err != nil {
		return nil, err
	}
	// Stored mappings must identify the requested server and country.
	if record.GuildID != r.guildID || record.CountryID != country.ID {
		return nil, fmt.Errorf("saved embassy mapping has mismatched country details")
	}

	// A topic marker can recover a channel created before its mapping was successfully saved.
	if record.ChannelID == "" {
		marker := "deepstate:embassy:" + rowID
		channels, err := s.GuildChannels(r.guildID, discordgo.WithContext(ctx))
		if err != nil {
			return nil, err
		}
		for _, channel := range channels {
			if channel.Topic == marker {
				if record.ChannelID != "" {
					return nil, fmt.Errorf("multiple channels match this embassy; staff review is required")
				}
				record.ChannelID = channel.ID
			}
		}

		if record.ChannelID == "" {
			// An existing incomplete reservation may represent an uncertain creation; require staff review.
			if found {
				return nil, fmt.Errorf("an earlier embassy creation needs review; register its channel if it was created")
			}

			// Reserve with create-only storage before contacting Discord so conflicting requests do not create again.
			// Reserve the opening announcement with the new channel mapping for later admission.
			record.CreatedByBot = true
			record.AnnouncementState = "pending"
			claimed, err := r.store.writeEmbassyState(ctx, rowID, record, true)
			if err != nil {
				return nil, err
			}
			if !claimed {
				return nil, fmt.Errorf("another request is preparing this embassy; retry shortly")
			}

			// Persist the recovery marker in the channel topic as part of channel creation.
			template.Topic = marker
			channel, err := s.GuildChannelCreateComplex(
				r.guildID, template, discordgo.WithContext(ctx),
			)
			if err != nil {
				return nil, fmt.Errorf("embassy creation couldn't be confirmed: %w", err)
			}
			record.ChannelID = channel.ID
		}
	}

	// Recheck the resolved channel and its role visibility before confirming the mapping.
	channel, err := s.Channel(record.ChannelID, discordgo.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("the registered embassy channel needs staff review: %w", err)
	}
	if err := r.validateEmbassyChannel(settings, channel); err != nil {
		return nil, err
	}
	// Save both newly created and recovered mappings after Discord validation succeeds.
	if _, err := r.store.writeEmbassyState(ctx, rowID, record, false); err != nil {
		return nil, fmt.Errorf("embassy channel found but mapping save failed: %w", err)
	}
	return channel, nil
}
