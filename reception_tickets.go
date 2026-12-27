package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Shared custom ID identifies clicks on the reception panel button.
const receptionOpenButton = "deepstate:reception:open"

// receptionService holds this server's storage and API connections and per-owner request locks.
type receptionService struct {
	guildID string
	store   *appwriteArtwork
	api     *warEraClient // Reuse the War Era client for reception verification lookups.
	locks   sync.Map
}

// receptionCommandGroup defines /deepstate reception panel for publishing the entry panel.
func receptionCommandGroup() *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{
		Type:        discordgo.ApplicationCommandOptionSubCommandGroup,
		Name:        "reception",
		Description: "Manage Deep State reception",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "panel",
				Description: "Publish the Open ticket panel",
			},
		},
	}
}

// handle routes panel commands and button clicks, replying privately to the requesting member.
func (r *receptionService) handle(
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
) {
	// Ignore other servers and interactions without an identifiable member.
	if event.GuildID != r.guildID || event.Member == nil ||
		event.Member.User == nil {
		return
	}

	// Route citizen admission after the shared server/member checks and before embassy registration.
	if r.handleCitizenAdmission(s, event) {
		return
	}

	// Route embassy staff commands and confirmation buttons before embassy registration.
	if r.handleEmbassyStaff(s, event) {
		return
	}

	// Route embassy registration after the shared server/member checks.
	if r.handleEmbassyRegistration(s, event) {
		return
	}

	// Route verification buttons and modal submissions before ticket controls or panel handling.
	if r.handleVerification(s, event) {
		return
	}

	// Route ticket controls after the shared server/member checks, before panel handling.
	if r.handleTicketControl(s, event) {
		return
	}

	publishPanel := false
	switch event.Type {
	// Only the /deepstate reception panel command publishes a panel.
	case discordgo.InteractionApplicationCommand:
		data := event.ApplicationCommandData()
		if data.Name != "deepstate" || len(data.Options) != 1 {
			return
		}
		group := data.Options[0]
		if group.Name != "reception" || len(group.Options) != 1 ||
			group.Options[0].Name != "panel" {
			return
		}
		publishPanel = true

	// Accept the open button only on a message authored by this bot.
	case discordgo.InteractionMessageComponent:
		if event.MessageComponentData().CustomID != receptionOpenButton {
			return
		}
		if event.Message == nil || event.Message.Author == nil ||
			event.Message.Author.ID != s.State.User.ID {
			return
		}

	default:
		return
	}

	// Acknowledge privately before performing Discord and Appwrite requests.
	if err := s.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: discordgo.MessageFlagsEphemeral,
		},
	}); err != nil {
		log.Printf("Could not acknowledge reception interaction: %v", err)
		return
	}

	// Bound the complete operation with a forty-five-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	reply, err := r.process(ctx, s, event, publishPanel)
	if err != nil {
		log.Printf("Reception operation failed: %v", err)
		reply = "Reception couldn't complete this request. Please contact staff. Any reserved ticket will be checked again on your next attempt."
	}

	// Fill in the original private reply without triggering mentions.
	if _, err := s.InteractionResponseEdit(event.Interaction, &discordgo.WebhookEdit{
		Content:         &reply,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("Could not edit reception reply: %v", err)
	}
}

// process loads current settings and either publishes the panel or opens a member ticket.
func (r *receptionService) process(
	ctx context.Context,
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
	publishPanel bool,
) (string, error) {
	// Publishing requires Administrator; opening uses the configured reception channel.
	if publishPanel && !isBattleAdministrator(event.Member) {
		return "You need Administrator permission to publish the reception panel.", nil
	}
	if r.store == nil {
		return "Reception requires Appwrite to be configured.", nil
	}

	// Reload settings for each operation so saved changes apply without restarting.
	settings, err := r.store.loadReceptionSettings(ctx, r.guildID)
	if err != nil {
		return "", err
	}

	if !publishPanel && event.ChannelID != settings.ReceptionChannelID {
		return "Please use the panel in the configured reception channel.", nil
	}

	// Verify configured Discord resources before publishing or creating a ticket.
	channels, err := r.validateSettings(ctx, s, settings)
	if err != nil {
		return "", err
	}

	// Publish a public entry panel; its button is handled by this service.
	if publishPanel {
		_, err := s.ChannelMessageSendComplex(
			settings.ReceptionChannelID,
			&discordgo.MessageSend{
				Content: "**Welcome to Reception**\nOpen a private ticket to speak with our staff.",
				Components: []discordgo.MessageComponent{
					discordgo.ActionsRow{
						Components: []discordgo.MessageComponent{
							discordgo.Button{
								Label:    "Open ticket",
								Style:    discordgo.PrimaryButton,
								CustomID: receptionOpenButton,
							},
						},
					},
				},
				AllowedMentions: &discordgo.MessageAllowedMentions{},
			},
			discordgo.WithContext(ctx),
		)
		if err != nil {
			return "", err
		}
		return "Reception panel published.", nil
	}

	// Serialize requests by this member within the running process.
	ownerID := event.Member.User.ID
	value, _ := r.locks.LoadOrStore(ownerID, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	if err := ctx.Err(); err != nil {
		return "", err
	}

	// Refresh channels after acquiring the lock so a waiting click sees new tickets.
	channels, err = s.GuildChannels(r.guildID, discordgo.WithContext(ctx))
	if err != nil {
		return "", err
	}

	return r.openTicket(ctx, s, settings, channels, ownerID)
}

// validateSettings checks channel types and ensures staff roles exist in this server.
func (r *receptionService) validateSettings(
	ctx context.Context,
	s *discordgo.Session,
	settings *receptionSettings,
) ([]*discordgo.Channel, error) {
	channels, err := s.GuildChannels(r.guildID, discordgo.WithContext(ctx))
	if err != nil {
		return nil, err
	}

	// Reception and logging need text channels; tickets need a category.
	for _, expected := range []struct {
		id   string
		kind discordgo.ChannelType
	}{
		{settings.ReceptionChannelID, discordgo.ChannelTypeGuildText},
		{settings.TicketCategoryID, discordgo.ChannelTypeGuildCategory},
		{settings.LogChannelID, discordgo.ChannelTypeGuildText},
	} {
		index := slices.IndexFunc(channels, func(channel *discordgo.Channel) bool {
			return channel.ID == expected.id
		})
		if index < 0 || channels[index].Type != expected.kind {
			return nil, fmt.Errorf("reception channel/category %s is missing or has the wrong type", expected.id)
		}
	}

	roles, err := s.GuildRoles(r.guildID, discordgo.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	// Reject @everyone as a staff role to avoid granting all members ticket access.
	for _, id := range settings.StaffRoleIDs {
		if id == r.guildID || !slices.ContainsFunc(roles, func(role *discordgo.Role) bool {
			return role.ID == id
		}) {
			return nil, fmt.Errorf("invalid reception staff role %s", id)
		}
	}
	return channels, nil
}

// openTicket reserves storage before creating a channel and recovers an existing channel when possible.
func (r *receptionService) openTicket(
	ctx context.Context,
	s *discordgo.Session,
	settings *receptionSettings,
	channels []*discordgo.Channel,
	ownerID string,
) (string, error) {
	// A stable server-and-owner row ID lets repeated requests find the same reservation.
	rowID := feedRowID("reception-ticket", r.guildID, ownerID)
	ticket := receptionTicket{
		GuildID: r.guildID,
		OwnerID: ownerID,
		Status:  "reserved",
	}

	// Reserve the owner's ticket row, or inspect its existing state before deciding whether creation is safe.
	reserved, err := r.store.reserveReceptionTicket(ctx, rowID, ticket)
	if err != nil {
		return "", err
	}
	// Reuse the existing reservation, but verify it belongs to this server and applicant.
	if !reserved {
		ticket, err = r.store.loadReceptionTicket(ctx, rowID)
		if err != nil {
			return "", err
		}
		if ticket.GuildID != r.guildID || ticket.OwnerID != ownerID {
			return "", fmt.Errorf("reception ticket ownership mismatch")
		}
	}

	// A completed deletion allows a fresh reservation without carrying over old channel or control IDs.
	if ticket.Status == "deleted" {
		ticket = receptionTicket{
			GuildID: r.guildID,
			OwnerID: ownerID,
			Status:  "reserved",
		}
		if err := r.store.saveReceptionTicket(ctx, rowID, ticket); err != nil {
			return "", err
		}
		reserved = true
	}

	// The topic allows recovery if Discord created a channel before a save failed.
	marker := "deepstate:reception:" + rowID
	for _, channel := range channels {
		if channel.ID != ticket.ChannelID && channel.Topic != marker {
			continue
		}
		if channel.Type != discordgo.ChannelTypeGuildText {
			return "", fmt.Errorf("saved reception channel has the wrong type")
		}

		// Keep the recovered channel and controls message ID in the current ticket value.
		ticket.ChannelID = channel.ID

		if err := r.ensureTicketControls(ctx, s, rowID, &ticket); err != nil {
			return "", err
		}

		// A panel click must not reopen a closed ticket or override a pending staff action.
		switch ticket.Status {
		case "closed", "closing", "reopening", "deleting":
			return "Your previous ticket is closed or awaiting a staff action. Please ask reception staff to review it.", nil
		}

		// Reconcile the recovered channel with the saved ticket before numbering or renaming it.
		changed := ticket.ChannelID != channel.ID || ticket.Status != "open"
		ticket.ChannelID = channel.ID
		ticket.Status = "open"

		// Assign and save a number for older tickets; otherwise save only changed channel details.
		if ticket.Number == 0 {
			if err := r.store.numberReceptionTicket(ctx, rowID, &ticket); err != nil {
				return "", err
			}
		} else if changed {
			if err := r.store.saveReceptionTicket(ctx, rowID, ticket); err != nil {
				return "", err
			}
		}

		// Rename recovered tickets to match their saved number, using at least four digits.
		name := fmt.Sprintf("ticket-%04d", ticket.Number)
		if channel.Name != name {
			if _, err := s.ChannelEditComplex(
				channel.ID,
				&discordgo.ChannelEdit{Name: name},
				discordgo.WithContext(ctx),
			); err != nil {
				return "", fmt.Errorf("rename reception ticket: %w", err)
			}
		}

		// Refresh controls after reconciliation and numbering so the open ticket shows its current state.
		if err := r.ensureTicketControls(ctx, s, rowID, &ticket); err != nil {
			return "", err
		}

		return "Your ticket is <#" + channel.ID + ">.", nil
	}

	// Confirm deletion through Discord before replacing a saved channel.
	if !reserved && ticket.ChannelID != "" {
		_, lookupErr := s.Channel(ticket.ChannelID, discordgo.WithContext(ctx))
		if lookupErr == nil {
			return "Your ticket is <#" + ticket.ChannelID + ">.", nil
		}

		// Only Unknown Channel confirms deletion; other errors leave the saved ticket intact.
		var discordErr *discordgo.RESTError
		if !errors.As(lookupErr, &discordErr) ||
			discordErr.Message == nil ||
			discordErr.Message.Code != 10003 {
			return "", fmt.Errorf("check saved reception channel: %w", lookupErr)
		}

		// Discord confirmed Unknown Channel. Start a new numbered ticket.
		ticket.ChannelID = ""
		ticket.Number = 0
		ticket.Status = "reserved"
		if err := r.store.saveReceptionTicket(ctx, rowID, ticket); err != nil {
			return "", err
		}
	}

	// Reserved tickets may retry numbering; uncertain creation attempts require review if recovery failed.
	if !reserved && ticket.Status != "reserved" {
		return "A previous ticket creation needs staff review. Please contact staff before trying again.", nil
	}

	// Save the new ticket's number before creating its Discord channel.
	if err := r.store.numberReceptionTicket(ctx, rowID, &ticket); err != nil {
		return "", err
	}

	// Ticket participants can view, send messages, and read history.
	access := int64(discordgo.PermissionViewChannel |
		discordgo.PermissionSendMessages |
		discordgo.PermissionReadMessageHistory)

	// Deny @everyone visibility and explicitly allow the applicant and this bot.
	// Discord administrators retain access through their server permissions.
	overwrites := []*discordgo.PermissionOverwrite{
		{
			ID:   r.guildID,
			Type: discordgo.PermissionOverwriteTypeRole,
			Deny: discordgo.PermissionViewChannel,
		},
		{
			ID:    ownerID,
			Type:  discordgo.PermissionOverwriteTypeMember,
			Allow: access,
		},
		{
			ID:    s.State.User.ID,
			Type:  discordgo.PermissionOverwriteTypeMember,
			Allow: access,
		},
	}
	// Grant each configured staff role access once, without duplicate overwrites.
	seenRoles := make(map[string]bool)
	for _, roleID := range settings.StaffRoleIDs {
		if seenRoles[roleID] {
			continue
		}
		seenRoles[roleID] = true
		overwrites = append(overwrites, &discordgo.PermissionOverwrite{
			ID:    roleID,
			Type:  discordgo.PermissionOverwriteTypeRole,
			Allow: access,
		})
	}

	// Persist the creation attempt before contacting Discord.
	// A timeout can leave its result uncertain until the channel is recovered.
	ticket.Status = "creating"
	if err := r.store.saveReceptionTicket(ctx, rowID, ticket); err != nil {
		return "", err
	}

	// Create the private text channel under the configured category with a recovery marker.
	channel, err := s.GuildChannelCreateComplex(r.guildID, discordgo.GuildChannelCreateData{
		Name:                 fmt.Sprintf("ticket-%04d", ticket.Number),
		Type:                 discordgo.ChannelTypeGuildText,
		ParentID:             settings.TicketCategoryID,
		Topic:                marker,
		PermissionOverwrites: overwrites,
	}, discordgo.WithContext(ctx))
	if err != nil {
		return "", fmt.Errorf("create reception channel for %s: %w", ownerID, err)
	}

	// Record the created channel before sending optional welcome and staff-log messages.
	ticket.ChannelID = channel.ID
	ticket.Status = "open"
	if err := r.store.saveReceptionTicket(ctx, rowID, ticket); err != nil {
		return "", fmt.Errorf("channel %s created but ticket save failed: %w", channel.ID, err)
	}

	// Persist the controls message for the newly saved channel before sending its welcome.
	if err := r.ensureTicketControls(ctx, s, rowID, &ticket); err != nil {
		return "", fmt.Errorf("ticket opened but controls could not be saved: %w", err)
	}

	// Record the opening for staff without pinging the applicant again.
	if _, err := s.ChannelMessageSendComplex(settings.LogChannelID, &discordgo.MessageSend{
		Content:         fmt.Sprintf("Reception opened by <@%s> · <#%s>", ownerID, channel.ID),
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("Reception channel %s opened but staff log failed: %v", channel.ID, err)
	}

	return "Your reception ticket is ready: <#" + channel.ID + ">.", nil
}
