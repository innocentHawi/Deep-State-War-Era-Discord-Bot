package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Prefix identifies ticket-action buttons; their custom IDs also carry the action and owner ID.
const receptionControlPrefix = "deepstate:reception:ticket:"

// receptionTicketControls shows actions appropriate to the ticket's current state.
func receptionTicketControls(ownerID, status string) []discordgo.MessageComponent {
	var buttons []discordgo.MessageComponent

	switch status {
	case "open", "closing":
		// Closing remains available so an interrupted close can be retried.
		buttons = []discordgo.MessageComponent{
			discordgo.Button{
				Label:    "Close",
				Style:    discordgo.SecondaryButton,
				CustomID: receptionControlPrefix + "close:" + ownerID,
			},
		}

	case "closed":
		// Closed tickets offer staff the choice to reopen or request deletion.
		buttons = []discordgo.MessageComponent{
			discordgo.Button{
				Label:    "Reopen",
				Style:    discordgo.SuccessButton,
				CustomID: receptionControlPrefix + "reopen:" + ownerID,
			},
			discordgo.Button{
				Label:    "Delete",
				Style:    discordgo.DangerButton,
				CustomID: receptionControlPrefix + "delete:" + ownerID,
			},
		}

	case "reopening":
		// A pending reopen offers only its retry action.
		buttons = []discordgo.MessageComponent{
			discordgo.Button{
				Label:    "Retry reopen",
				Style:    discordgo.SuccessButton,
				CustomID: receptionControlPrefix + "reopen:" + ownerID,
			},
		}

	case "deleting":
		// A pending deletion offers only its deletion retry action.
		buttons = []discordgo.MessageComponent{
			discordgo.Button{
				Label:    "Retry deletion",
				Style:    discordgo.DangerButton,
				CustomID: receptionControlPrefix + "delete:" + ownerID,
			},
		}

	default:
		// Other states have no ticket controls to display.
		return []discordgo.MessageComponent{}
	}

	return []discordgo.MessageComponent{
		discordgo.ActionsRow{Components: buttons},
	}
}

// receptionDiscordError checks a Discord API error code even when the error is wrapped.
func receptionDiscordError(err error, code int) bool {
	var restErr *discordgo.RESTError
	return errors.As(err, &restErr) &&
		restErr.Message != nil &&
		restErr.Message.Code == code
}

// Save the controls message ID so it can be updated after a restart.
func (r *receptionService) ensureTicketControls(
	ctx context.Context,
	s *discordgo.Session,
	rowID string,
	ticket *receptionTicket,
) error {
	// Choose readable status text, guidance, and an embed color for the saved ticket state.
	status := ticket.Status
	description := "Welcome. Your reception team will assist you in this private channel."
	color := 0xB33A3A

	switch ticket.Status {
	case "open":
		status = "Open"
	case "closed":
		status = "Closed"
		description = "This ticket is closed. Reception staff can reopen it or delete it."
		color = 0x747F8D
	case "closing":
		status = "Closing"
		description = "Closure is in progress. Staff can retry Close if the operation was interrupted."
		color = 0xE0A526
	case "reopening":
		status = "Reopening"
		description = "Reopening is in progress. Staff can retry if the operation was interrupted."
		color = 0xE0A526
	case "deleting":
		status = "Deletion pending"
		description = "Staff can retry deletion and confirm it to finish removing this ticket."
		color = 0xE0A526
	}

	// Combine the welcome, applicant, status, and staff-control guidance into one message.
	embeds := []*discordgo.MessageEmbed{
		{
			Title:       fmt.Sprintf("Reception · Ticket #%04d", ticket.Number),
			Description: description,
			Color:       color,
			Fields: []*discordgo.MessageEmbedField{
				{
					Name:   "Applicant",
					Value:  "<@" + ticket.OwnerID + ">",
					Inline: true,
				},
				{
					Name:   "Status",
					Value:  status,
					Inline: true,
				},
			},
			Footer: &discordgo.MessageEmbedFooter{
				Text: "Ticket controls require reception staff.",
			},
		},
	}
	// Show the saved account-verification progress alongside the applicant and ticket status.
	embeds[0].Fields = append(
		embeds[0].Fields,
		receptionVerificationField(ticket),
	)
	// Show Admission only when the ticket has verified account ownership.
	if field := receptionEligibilityField(ticket); field != nil {
		embeds[0].Fields = append(embeds[0].Fields, field)
	}
	// Show citizen-admission progress when a saved result exists for this ticket.
	if field := receptionCitizenField(ticket); field != nil {
		embeds[0].Fields = append(embeds[0].Fields, field)
	}
	components := receptionTicketControls(ticket.OwnerID, ticket.Status)
	// Open tickets put the applicant's account-link button before the staff controls.
	if ticket.Status == "open" {
		components = append([]discordgo.MessageComponent{
			discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.Button{
						Label: "Link War Era account",
						Style: discordgo.PrimaryButton,
						CustomID: receptionVerificationPrefix + "start:" +
							ticket.OwnerID,
					},
				},
			},
		}, components...)
	}
	// Clear any previous plain-text content when converting an existing message to an embed.
	content := ""

	// Update the saved controls message first, preserving its ID across state changes and restarts.
	if ticket.ControlMessageID != "" {
		_, err := s.ChannelMessageEditComplex(&discordgo.MessageEdit{
			ID:              ticket.ControlMessageID,
			Channel:         ticket.ChannelID,
			Content:         &content,
			Embeds:          &embeds,
			Components:      &components,
			AllowedMentions: &discordgo.MessageAllowedMentions{},
		}, discordgo.WithContext(ctx))
		if err == nil {
			return nil
		}
		// Only Unknown Message permits replacement; other failures remain errors.
		if !receptionDiscordError(err, 10008) {
			return err
		}
	}

	// Send the combined embed and controls if no existing message can be updated.
	message, err := s.ChannelMessageSendComplex(
		ticket.ChannelID,
		&discordgo.MessageSend{
			Embeds:          embeds,
			Components:      components,
			AllowedMentions: &discordgo.MessageAllowedMentions{},
		},
		discordgo.WithContext(ctx),
	)
	if err != nil {
		return err
	}

	// Save the new message ID for future updates.
	ticket.ControlMessageID = message.ID
	return r.store.saveReceptionTicket(ctx, rowID, *ticket)
}

// Return true only when this interaction belongs to the ticket controls.
func (r *receptionService) handleTicketControl(
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
) bool {
	if event.Type != discordgo.InteractionMessageComponent {
		return false
	}
	input, matched := strings.CutPrefix(
		event.MessageComponentData().CustomID,
		receptionControlPrefix,
	)
	if !matched {
		return false
	}

	// Validate the owner ID and accept controls only from a message authored by this bot.
	action, ownerID, valid := strings.Cut(input, ":")
	if !valid || !validReceptionDiscordID(ownerID) ||
		event.Message == nil || event.Message.Author == nil ||
		event.Message.Author.ID != s.State.User.ID {
		return true
	}

	// Acknowledge privately before network work; the result and deletion prompt stay private.
	if err := s.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: discordgo.MessageFlagsEphemeral,
		},
	}); err != nil {
		log.Printf("Could not acknowledge ticket control: %v", err)
		return true
	}

	// Bound the action and its reply with a forty-five-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	reply, confirm, err := r.changeTicket(ctx, s, event, action, ownerID)
	if err != nil {
		log.Printf("Ticket control %s failed for %s: %v", action, ownerID, err)
		reply = "The ticket action couldn't finish. Staff can check the logs and retry the same action."
	}

	// Successful deletion removes the channel containing the interaction reply.
	// The completed action is recorded in Appwrite and the staff log.
	if action == "confirm" && err == nil {
		return true
	}

	// Offer confirmation only when a delete request passed validation without errors.
	components := []discordgo.MessageComponent{}
	if confirm && err == nil {
		components = []discordgo.MessageComponent{
			discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.Button{
						Label:    "Confirm deletion",
						Style:    discordgo.DangerButton,
						CustomID: receptionControlPrefix + "confirm:" + ownerID,
					},
					discordgo.Button{
						Label:    "Cancel",
						Style:    discordgo.SecondaryButton,
						CustomID: receptionControlPrefix + "cancel:" + ownerID,
					},
				},
			},
		}
	}

	// Replace the private acknowledgement, clearing confirmation buttons when none are needed.
	if _, err := s.InteractionResponseEdit(event.Interaction, &discordgo.WebhookEdit{
		Content:         &reply,
		Components:      &components,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("Could not edit ticket control reply: %v", err)
	}
	return true
}

// changeTicket validates access, records state transitions, and applies the requested Discord action.
// The boolean result requests a deletion confirmation prompt rather than confirming a completed action.
func (r *receptionService) changeTicket(
	ctx context.Context,
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
	action, ownerID string,
) (string, bool, error) {
	if r.store == nil {
		return "Reception requires Appwrite.", false, nil
	}
	// Read current staff roles and log-channel settings for every action.
	settings, err := r.store.loadReceptionSettings(ctx, r.guildID)
	if err != nil {
		return "", false, err
	}

	// Administrators or configured staff roles may manage tickets; @everyone is excluded.
	staff := isBattleAdministrator(event.Member) ||
		slices.ContainsFunc(settings.StaffRoleIDs, func(roleID string) bool {
			return roleID != r.guildID && slices.Contains(event.Member.Roles, roleID)
		})

	// Recheck staff access for every action, even when an applicant can see the buttons.
	if !staff {
		return "Only reception staff can close, reopen, or delete tickets.", false, nil
	}

	// Serialize actions with ticket opening for this owner within the running process.
	value, _ := r.locks.LoadOrStore(ownerID, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	if err := ctx.Err(); err != nil {
		return "", false, err
	}

	rowID := feedRowID("reception-ticket", r.guildID, ownerID)
	ticket, err := r.store.loadReceptionTicket(ctx, rowID)
	if err != nil {
		return "", false, err
	}
	// Reject controls from another server, another owner, or an earlier ticket channel.
	if ticket.GuildID != r.guildID || ticket.OwnerID != ownerID ||
		ticket.ChannelID != event.ChannelID {
		return "These controls belong to a different or previous ticket.", false, nil
	}

	// Track pending states so the same action can retry after an interrupted operation.
	var pending, completed string
	switch action {
	case "cancel":
		return "Deletion cancelled.", false, nil

	// Request confirmation for a closed ticket or again when retrying an interrupted deletion.
	case "delete":
		if ticket.Status != "closed" && ticket.Status != "deleting" {
			return "Close the ticket before deleting it.", false, nil
		}
		return fmt.Sprintf(
			"Delete ticket #%04d permanently? This removes the channel and its messages.",
			ticket.Number,
		), true, nil

	case "confirm":
		if ticket.Status != "closed" && ticket.Status != "deleting" {
			return "Close the ticket before deleting it.", false, nil
		}
		pending, completed = "deleting", "deleted"

	case "close":
		if ticket.Status == "closed" {
			return "This ticket is already closed.", false, nil
		}
		if ticket.Status != "open" && ticket.Status != "closing" {
			return "This ticket has another operation in progress.", false, nil
		}
		pending, completed = "closing", "closed"

	case "reopen":
		if ticket.Status == "open" {
			return "This ticket is already open.", false, nil
		}
		if ticket.Status != "closed" && ticket.Status != "reopening" {
			return "This ticket has another operation in progress.", false, nil
		}
		pending, completed = "reopening", "open"

	default:
		return "Unknown ticket action.", false, nil
	}

	// Save intent and actor before contacting Discord, preserving uncertain operations for retry.
	ticket.Status = pending
	ticket.LastActorID = event.Member.User.ID
	if err := r.store.saveReceptionTicket(ctx, rowID, ticket); err != nil {
		return "", false, err
	}

	channelID := ticket.ChannelID
	// Treat Unknown Channel as an already-completed deletion and clear saved channel references.
	if action == "confirm" {
		_, err = s.ChannelDelete(channelID, discordgo.WithContext(ctx))
		if err != nil && !receptionDiscordError(err, 10003) {
			return "", false, err
		}
		ticket.ChannelID = ""
		ticket.ControlMessageID = ""
	} else {
		channel, err := s.Channel(channelID, discordgo.WithContext(ctx))
		if err != nil {
			return "", false, err
		}

		// Preserve unrelated permissions in the applicant's existing override.
		var allow, deny int64
		for _, overwrite := range channel.PermissionOverwrites {
			if overwrite.Type == discordgo.PermissionOverwriteTypeMember &&
				overwrite.ID == ownerID {
				allow, deny = overwrite.Allow, overwrite.Deny
				break
			}
		}

		access := int64(discordgo.PermissionViewChannel |
			discordgo.PermissionSendMessages |
			discordgo.PermissionReadMessageHistory)

		// Close denies applicant access; reopen restores it while preserving unrelated permission bits.
		if action == "close" {
			allow &^= access
			deny |= access
		} else {
			allow |= access
			deny &^= access
		}

		if err := s.ChannelPermissionSet(
			channelID, ownerID, discordgo.PermissionOverwriteTypeMember,
			allow, deny, discordgo.WithContext(ctx),
		); err != nil {
			return "", false, err
		}
	}

	// Mark completion only after Discord succeeds; a save failure leaves the stored pending state.
	ticket.Status = completed
	if err := r.store.saveReceptionTicket(ctx, rowID, ticket); err != nil {
		return "", false, fmt.Errorf(
			"Discord action succeeded but final ticket save failed: %w", err,
		)
	}

	reply := fmt.Sprintf("Ticket #%04d %s.", ticket.Number, completed)
	// Refresh controls for surviving channels; a refresh failure does not undo the completed action.
	if completed != "deleted" {
		if err := r.ensureTicketControls(ctx, s, rowID, &ticket); err != nil {
			log.Printf("Ticket action succeeded but controls refresh failed: %v", err)
			reply += " The controls message couldn't refresh."
		}
	}

	// Log the actor and applicant without pinging them; keep the original channel ID after deletion.
	if _, err := s.ChannelMessageSendComplex(settings.LogChannelID, &discordgo.MessageSend{
		Content: fmt.Sprintf(
			"Ticket #%04d %s by <@%s> · Applicant <@%s> · Channel ID %s",
			ticket.Number, completed, ticket.LastActorID, ownerID, channelID,
		),
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("Ticket action succeeded but staff log failed: %v", err)
		reply += " The staff log couldn't be posted."
	}

	return reply, false, nil
}
