package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Prefix identifies embassy revocation confirmation and cancellation buttons.
const embassyStaffPrefix = "deepstate:embassy:"

// embassyMemberCommand builds a staff subcommand with a required server-member option.
func embassyMemberCommand(
	name, description string,
) *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{
		Type:        discordgo.ApplicationCommandOptionSubCommand,
		Name:        name,
		Description: description,
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionUser,
				Name:        "member",
				Description: "Server member",
				Required:    true,
			},
		},
	}
}

// handleEmbassyStaff routes admission/revocation commands and confirmation clicks after shared server/member checks.
// It returns true when an interaction belongs to this handler, including rejected requests.
func (r *receptionService) handleEmbassyStaff(
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
) bool {
	var action, ownerID string
	// Slash commands have no confirmation revision; buttons must supply a nonnegative saved revision.
	revision := int64(-1)

	switch event.Type {
	case discordgo.InteractionApplicationCommand:
		data := event.ApplicationCommandData()
		if data.Name != "deepstate" || len(data.Options) != 1 {
			return false
		}

		group := data.Options[0]
		if group.Name != "embassy" || len(group.Options) != 1 {
			return false
		}

		action = group.Options[0].Name
		if action != "admit" && action != "revoke" {
			return false
		}

		for _, option := range group.Options[0].Options {
			if option.Name == "member" {
				ownerID, _ = option.Value.(string)
			}
		}

	case discordgo.InteractionMessageComponent:
		input, matched := strings.CutPrefix(
			event.MessageComponentData().CustomID,
			embassyStaffPrefix,
		)
		if !matched {
			return false
		}

		// Accept confirmation controls only from messages authored by this bot.
		if event.Message == nil ||
			event.Message.Author == nil ||
			event.Message.Author.ID != s.State.User.ID {
			return true
		}

		parts := strings.Split(input, ":")
		if len(parts) != 4 ||
			(parts[0] != "confirm" && parts[0] != "cancel") {
			return true
		}

		action, ownerID = parts[0], parts[1]

		var err error
		revision, err = strconv.ParseInt(parts[2], 10, 64)
		if err != nil || revision < 0 {
			return true
		}

		// Bind confirmation to the staff member who requested it, not just the target applicant.
		if parts[3] != event.Member.User.ID {
			_ = s.InteractionRespond(
				event.Interaction,
				&discordgo.InteractionResponse{
					Type: discordgo.InteractionResponseChannelMessageWithSource,
					Data: &discordgo.InteractionResponseData{
						Content: "Only the staff member who requested this action can confirm it.",
						Flags:   discordgo.MessageFlagsEphemeral,
					},
				},
			)
			return true
		}

	default:
		return false
	}

	// Commands get private deferred replies; button clicks update the existing confirmation message.
	response := &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Flags: discordgo.MessageFlagsEphemeral,
		},
	}

	if event.Type == discordgo.InteractionMessageComponent {
		// Update the confirmation itself and clear its buttons.
		response.Type = discordgo.InteractionResponseDeferredMessageUpdate
		response.Data = nil
	}

	if err := s.InteractionRespond(
		event.Interaction, response,
	); err != nil {
		log.Printf("Could not acknowledge embassy staff action: %v", err)
		return true
	}

	// Bound storage, Discord changes, and the reply with a forty-five-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	reply, confirmation, err := r.changeEmbassyAccess(
		ctx, s, event, action, ownerID, revision,
	)
	if err != nil {
		log.Printf(
			"Embassy staff action %s failed for %s: %v",
			action, ownerID, err,
		)
		reply = "The embassy action couldn't finish: " + err.Error() +
			"\nResolve the issue and retry the same command."
	}

	components := []discordgo.MessageComponent{}
	// Bind confirmation buttons to the member, current admission revision, and requesting staff ID.
	if confirmation != nil && err == nil {
		suffix := ownerID + ":" +
			strconv.FormatInt(confirmation.Revision, 10) + ":" +
			event.Member.User.ID

		components = append(
			components,
			discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.Button{
						Label:    "Confirm revocation",
						Style:    discordgo.DangerButton,
						CustomID: embassyStaffPrefix + "confirm:" + suffix,
					},
					discordgo.Button{
						Label:    "Cancel",
						Style:    discordgo.SecondaryButton,
						CustomID: embassyStaffPrefix + "cancel:" + suffix,
					},
				},
			},
		)
	}

	// Replace the acknowledgement and clear buttons when no further confirmation is needed.
	if _, err := s.InteractionResponseEdit(
		event.Interaction,
		&discordgo.WebhookEdit{
			Content:         &reply,
			Components:      &components,
			AllowedMentions: &discordgo.MessageAllowedMentions{},
		},
		discordgo.WithContext(ctx),
	); err != nil {
		log.Printf("Could not edit embassy staff reply: %v", err)
	}

	return true
}

// changeEmbassyAccess rechecks staff access and manages saved admission or revocation progress.
func (r *receptionService) changeEmbassyAccess(
	ctx context.Context,
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
	action, ownerID string,
	revision int64,
) (string, *receptionEmbassyAdmission, error) {
	if r.store == nil {
		return "Appwrite is required for embassy access management.", nil, nil
	}

	settings, err := r.store.loadReceptionSettings(ctx, r.guildID)
	if err != nil {
		return "", nil, err
	}

	// Use the same staff authorization rule as citizen approval.
	if !receptionCitizenStaff(event.Member, settings, r.guildID) {
		return "Only reception staff can manage embassy access.", nil, nil
	}

	if !validReceptionDiscordID(ownerID) {
		return "Select a server member.", nil, nil
	}

	if action == "cancel" {
		return "Embassy revocation cancelled.", nil, nil
	}

	// Serialize local operations for this member with ticket, verification, and admission changes.
	value, _ := r.locks.LoadOrStore(ownerID, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	if err := ctx.Err(); err != nil {
		return "", nil, err
	}

	rowID := feedRowID("embassy-member", r.guildID, ownerID)

	var admission receptionEmbassyAdmission
	found, err := r.store.readEmbassyState(ctx, rowID, &admission)
	if err != nil {
		return "", nil, err
	}

	// Reject records whose server/member identity does not match the requested target.
	if found &&
		(admission.GuildID != r.guildID || admission.OwnerID != ownerID) {
		return "", nil, fmt.Errorf(
			"saved embassy admission has mismatched ownership",
		)
	}

	if action == "revoke" || action == "confirm" {
		if !found {
			return "There is no saved embassy admission for this member.", nil, nil
		}

		if admission.State == "revoked" {
			return "This member's delegate access is already revoked.", nil, nil
		}

		// Request confirmation without changing access; the revision detects later admission changes.
		if action == "revoke" {
			return fmt.Sprintf(
				"Revoke <@%s>'s individual embassy access and saved Diplomat role?",
				ownerID,
			), &admission, nil
		}

		if err := checkEmbassyConfirmation(
			admission, revision,
		); err != nil {
			return "", nil, err
		}

		// Reflect completed or partial revocation progress on any compatible existing ticket.
		defer func() {
			if err := r.refreshEmbassyTicket(
				ctx, s, &admission, nil,
			); err != nil {
				log.Printf(
					"Embassy revocation ticket refresh failed: %v", err,
				)
			}
		}()

		// Supply persistence and Discord actions to the resumable revocation state machine.
		err := finishEmbassyRevocation(
			&admission,
			event.Member.User.ID,
			embassyRevocationActions{
				save: func() error {
					_, err := r.store.writeEmbassyState(
						ctx, rowID, &admission, false,
					)
					return err
				},

				denyChannel: func() error {
					return r.denyEmbassyMember(ctx, s, &admission)
				},

				removeDiplomat: func() error {
					if admission.RoleID == "" {
						return nil
					}

					err := s.GuildMemberRoleRemove(
						r.guildID,
						ownerID,
						admission.RoleID,
						discordgo.WithContext(ctx),
					)

					// An absent member or deleted role has no role to remove.
					if receptionDiscordError(err, 10007) ||
						receptionDiscordError(err, 10011) {
						return nil
					}

					return err
				},
			},
		)
		if err != nil {
			return "", nil, err
		}

		r.logEmbassyStaff(
			ctx, s, settings,
			ownerID, event.Member.User.ID,
			"revoked", admission.ChannelID,
		)

		return "Individual embassy access and Diplomat removed. The member can submit their linked account again for a fresh eligibility check.", nil, nil
	}

	if action != "admit" {
		return "Unknown embassy action.", nil, nil
	}

	if !settings.EmbassyEnabled || r.api == nil {
		return "Configure and enable embassy admission first.", nil, nil
	}

	// Staff admission still requires a saved ownership link and a fresh War Era profile.
	link, err := r.store.loadReceptionAccountLink(
		ctx, r.guildID, ownerID,
	)
	if err != nil {
		return "", nil, err
	}
	if link == nil {
		return "This member must prove ownership of their War Era account first.", nil, nil
	}

	player, err := r.api.getReceptionPlayer(ctx, link.PlayerID)
	if err != nil {
		return "", nil, err
	}

	if player.Country == kenyaFeedCountryID {
		return "This is a Kenyan citizen. Use /deepstate citizen admit.", nil, nil
	}

	// Confirm a human server member before granting access or assigning roles.
	member, err := s.GuildMember(
		r.guildID, ownerID, discordgo.WithContext(ctx),
	)
	if err != nil {
		return "", nil, err
	}
	if member.User == nil ||
		member.User.ID != ownerID ||
		member.User.Bot {
		return "Select a human server member.", nil, nil
	}

	// Build a temporary verified ticket for country resolution and the existing admission pipeline.
	ticket := receptionTicket{
		GuildID: r.guildID,
		OwnerID: ownerID,
		Verification: &receptionVerification{
			PlayerID:   player.ID,
			Username:   player.Username,
			CountryID:  player.Country,
			State:      "verified",
			VerifiedAt: link.VerifiedAt,
		},
	}

	r.checkReceptionEligibility(ctx, &ticket)

	eligibility := ticket.Verification.Eligibility
	if eligibility == nil ||
		eligibility.CountryName == "" ||
		eligibility.CountryCode == "" {
		return "The player's current country couldn't be resolved. Retry shortly.", nil, nil
	}

	// Explicit staff approval permits foreign applicants without government office.
	admission = receptionEmbassyAdmission{
		GuildID:    r.guildID,
		OwnerID:    ownerID,
		PlayerID:   player.ID,
		CountryID:  player.Country,
		State:      "pending",
		ApprovedBy: event.Member.User.ID,
	}
	ticket.Verification.Embassy = &admission

	// Serialize country embassy creation/mapping while the member lock remains held.
	countryValue, _ := r.locks.LoadOrStore(
		"embassy:"+player.Country, &sync.Mutex{},
	)
	countryLock := countryValue.(*sync.Mutex)
	countryLock.Lock()
	defer countryLock.Unlock()

	err = r.grantEmbassyAdmission(
		ctx, s, settings, &ticket, &admission,
	)
	if err != nil {
		admission.Reason = err.Error()
	}

	// Attach fresh verification and admission progress to an existing ticket when possible.
	if refreshErr := r.refreshEmbassyTicket(
		ctx, s, &admission, ticket.Verification,
	); refreshErr != nil {
		log.Printf(
			"Embassy staff admission ticket refresh failed: %v",
			refreshErr,
		)
	}

	if err != nil {
		return "", nil, err
	}

	if admission.State != "admitted" {
		return "Finish the pending revocation with /deepstate embassy revoke before admitting this member again.", nil, nil
	}

	r.logEmbassyStaff(
		ctx, s, settings,
		ownerID, event.Member.User.ID,
		"admitted", admission.ChannelID,
	)

	return "Embassy admission completed: <#" + admission.ChannelID +
		">. Diplomat assigned and Unverified removed.", nil, nil
}

// Revoked access requires explicit staff approval or a fresh validated reapplication; revoking remains blocked.
func embassyGrantAllowed(
	previous, next receptionEmbassyAdmission,
	found bool,
	roleID string,
) (bool, error) {
	if !found {
		return true, nil
	}

	if previous.GuildID != next.GuildID ||
		previous.OwnerID != next.OwnerID ||
		previous.PlayerID != next.PlayerID {
		return false, fmt.Errorf(
			"the saved admission has different account details; staff review is required",
		)
	}

	if previous.State == "revoking" {
		return false, nil
	}

	if previous.State == "revoked" {
		// Permit explicit staff approval or a reapplication validated for the current request.
		return next.ApprovedBy != "" || next.Reapplication, nil
	}

	if previous.CountryID != next.CountryID {
		return false, fmt.Errorf(
			"revoke the previous country's admission before admitting this member to another embassy",
		)
	}

	if previous.RoleID != "" && previous.RoleID != roleID {
		return false, fmt.Errorf(
			"the Diplomat role changed; staff review is required",
		)
	}

	return true, nil
}

// checkEmbassyConfirmation rejects stale confirmations after the saved admission revision changes.
func checkEmbassyConfirmation(
	admission receptionEmbassyAdmission,
	revision int64,
) error {
	if revision != admission.Revision || revision < 0 {
		return fmt.Errorf(
			"the admission changed after confirmation was requested; run /deepstate embassy revoke again",
		)
	}
	return nil
}

// embassyAdmissionRevision advances revisions for new or explicit grants while preserving identical automatic refreshes.
func embassyAdmissionRevision(
	previous, next receptionEmbassyAdmission,
	found bool,
) int64 {
	revision := previous.Revision

	// An identical automatic refresh keeps a pending staff confirmation valid.
	if !found ||
		previous.State != "admitted" ||
		next.ApprovedBy != "" {
		revision++
	}

	return revision
}

// embassyRevocationActions separates state transitions from storage and Discord calls for testing.
type embassyRevocationActions struct {
	save           func() error
	denyChannel    func() error
	removeDiplomat func() error
}

// finishEmbassyRevocation records intent, denies channel access, removes Diplomat, and saves completion.
func finishEmbassyRevocation(
	admission *receptionEmbassyAdmission,
	actorID string,
	actions embassyRevocationActions,
) error {
	// Save intent and advance the revision before changing Discord permissions.
	admission.State = "revoking"
	admission.RevokedBy = actorID
	admission.Revision++

	if err := actions.save(); err != nil {
		return fmt.Errorf(
			"couldn't save revocation before changing access: %w", err,
		)
	}

	if err := actions.denyChannel(); err != nil {
		return fmt.Errorf(
			"revocation is pending; channel access removal couldn't be confirmed: %w",
			err,
		)
	}

	// Persist confirmed access removal before attempting the role removal.
	admission.AccessGranted = false
	if err := actions.save(); err != nil {
		return fmt.Errorf(
			"channel access removed, but revocation progress couldn't be saved: %w",
			err,
		)
	}

	if err := actions.removeDiplomat(); err != nil {
		return fmt.Errorf(
			"channel access removed, but Diplomat removal couldn't be confirmed: %w",
			err,
		)
	}

	// Mark completion only after both Discord operations succeed.
	admission.DiplomatGranted = false
	admission.State = "revoked"
	admission.Reason = ""
	// Capture this completed revocation before persisting the final state.
	admission.LastRevocation = embassyRevocationSnapshot(*admission)

	if err := actions.save(); err != nil {
		return fmt.Errorf(
			"delegate access removed, but final revocation save failed: %w",
			err,
		)
	}

	return nil
}

// denyEmbassyMember explicitly denies this member access while preserving unrelated override bits.
func (r *receptionService) denyEmbassyMember(
	ctx context.Context,
	s *discordgo.Session,
	admission *receptionEmbassyAdmission,
) error {
	if admission.ChannelID == "" {
		return nil
	}

	channel, err := s.Channel(
		admission.ChannelID, discordgo.WithContext(ctx),
	)
	// A deleted channel has no access left to remove. Other lookup failures remain errors.
	if receptionDiscordError(err, 10003) {
		return nil
	}
	if err != nil {
		return err
	}
	if channel.GuildID != r.guildID {
		return fmt.Errorf("saved embassy channel belongs to another server")
	}

	var allow, deny int64
	for _, overwrite := range channel.PermissionOverwrites {
		if overwrite.Type == discordgo.PermissionOverwriteTypeMember &&
			overwrite.ID == admission.OwnerID {
			allow, deny = overwrite.Allow, overwrite.Deny
			break
		}
	}

	access := int64(
		discordgo.PermissionViewChannel |
			discordgo.PermissionSendMessages |
			discordgo.PermissionReadMessageHistory,
	)

	return s.ChannelPermissionSet(
		channel.ID,
		admission.OwnerID,
		discordgo.PermissionOverwriteTypeMember,
		allow&^access,
		deny|access,
		discordgo.WithContext(ctx),
	)
}

// refreshEmbassyTicket updates an existing matching ticket without creating a new ticket.
func (r *receptionService) refreshEmbassyTicket(
	ctx context.Context,
	s *discordgo.Session,
	admission *receptionEmbassyAdmission,
	fresh *receptionVerification,
) error {
	rowID := feedRowID(
		"reception-ticket", r.guildID, admission.OwnerID,
	)

	var ticket receptionTicket
	found, err := r.store.readEmbassyState(ctx, rowID, &ticket)
	if err != nil || !found {
		return err
	}

	if ticket.GuildID != r.guildID ||
		ticket.OwnerID != admission.OwnerID {
		return fmt.Errorf("ticket ownership mismatch")
	}

	// Staff admission may supply a freshly verified profile; revocation reuses the saved one.
	if fresh != nil {
		ticket.Verification = fresh
	}

	// Only attach admission details to a verified ticket for the same War Era player.
	if ticket.Verification == nil ||
		ticket.Verification.State != "verified" ||
		ticket.Verification.PlayerID != admission.PlayerID {
		return nil
	}

	ticket.Verification.Embassy = admission

	if err := r.store.saveReceptionTicket(
		ctx, rowID, ticket,
	); err != nil {
		return err
	}

	if ticket.ChannelID != "" &&
		(ticket.Status == "open" || ticket.Status == "closed") {
		return r.ensureTicketControls(ctx, s, rowID, &ticket)
	}

	return nil
}

// logEmbassyStaff records the completed action without pinging the member or approving staff.
func (r *receptionService) logEmbassyStaff(
	ctx context.Context,
	s *discordgo.Session,
	settings *receptionSettings,
	ownerID, actorID, action, channelID string,
) {
	if _, err := s.ChannelMessageSendComplex(
		settings.LogChannelID,
		&discordgo.MessageSend{
			Content: fmt.Sprintf(
				"Embassy delegate access %s · Member <@%s> · Staff <@%s> · Channel ID %s",
				action, ownerID, actorID, channelID,
			),
			AllowedMentions: &discordgo.MessageAllowedMentions{},
		},
		discordgo.WithContext(ctx),
	); err != nil {
		log.Printf("Embassy action completed but staff log failed: %v", err)
	}
}
