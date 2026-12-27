package main

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Used when the saved announcement template is blank; {mention} is replaced for the admitted member.
const defaultCitizenAnnouncement = "🇰🇪 **Another name joins Kenya’s ranks.**\nWelcome aboard, {mention}—your place in the Republic is confirmed."

// Citizen records survive ticket deletion.
type receptionCitizenAdmission struct {
	GuildID             string    `json:"guild_id"`
	OwnerID             string    `json:"owner_id"`
	PlayerID            string    `json:"player_id"`
	ApprovedBy          string    `json:"approved_by"`
	RoleIDs             []string  `json:"role_ids"`
	UnverifiedRoleID    string    `json:"unverified_role_id"`
	State               string    `json:"state"`
	RolesGranted        bool      `json:"roles_granted"`
	ApprovedAt          time.Time `json:"approved_at,omitempty"`
	AnnouncementChannel string    `json:"announcement_channel"`
	AnnouncementText    string    `json:"announcement_text"`
	AnnouncementState   string    `json:"announcement_state"`
	AnnouncementID      string    `json:"announcement_id,omitempty"`
}

// Store a small display snapshot in the ticket.
type receptionCitizenStatus struct {
	State        string    `json:"state"`
	RolesGranted bool      `json:"roles_granted"`
	ApprovedBy   string    `json:"approved_by"`
	ApprovedAt   time.Time `json:"approved_at,omitempty"`
}

// citizenCommandGroup defines /deepstate citizen admit with a required server member.
func citizenCommandGroup() *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{
		Type:        discordgo.ApplicationCommandOptionSubCommandGroup,
		Name:        "citizen",
		Description: "Approve verified Kenyan citizens",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "admit",
				Description: "Assign citizen roles and complete admission",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Type:        discordgo.ApplicationCommandOptionUser,
						Name:        "member",
						Description: "Member with a verified Kenyan War Era account",
						Required:    true,
					},
				},
			},
		},
	}
}

// receptionCitizenStaff allows administrators or configured reception staff, excluding @everyone.
func receptionCitizenStaff(
	member *discordgo.Member,
	settings *receptionSettings,
	guildID string,
) bool {
	if member == nil || member.User == nil || settings == nil {
		return false
	}

	return isBattleAdministrator(member) ||
		slices.ContainsFunc(settings.StaffRoleIDs, func(id string) bool {
			return id != guildID && slices.Contains(member.Roles, id)
		})
}

// handleCitizenAdmission routes admission commands after the shared reception server/member checks.
// It acknowledges privately before validating and applying admission.
func (r *receptionService) handleCitizenAdmission(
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
	if group.Name != "citizen" ||
		len(group.Options) != 1 ||
		group.Options[0].Name != "admit" {
		return false
	}

	if err := s.InteractionRespond(
		event.Interaction,
		&discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{
				Flags: discordgo.MessageFlagsEphemeral,
			},
		},
	); err != nil {
		log.Printf("Could not acknowledge citizen admission: %v", err)
		return true
	}

	// Bound role operations, storage requests, and the reply with a forty-five-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	var ownerID string
	for _, option := range group.Options[0].Options {
		if option.Name == "member" {
			ownerID, _ = option.Value.(string)
		}
	}

	reply, err := r.admitCitizen(ctx, s, event, ownerID)
	if err != nil {
		log.Printf("Citizen admission failed for %s: %v", ownerID, err)
		reply = "Citizen admission couldn't finish: " + err.Error() +
			"\nRetry the same command after resolving the issue."
	}

	// Update the private reply without allowing displayed user mentions to ping.
	if _, err := s.InteractionResponseEdit(
		event.Interaction,
		&discordgo.WebhookEdit{
			Content:         &reply,
			AllowedMentions: &discordgo.MessageAllowedMentions{},
		},
		discordgo.WithContext(ctx),
	); err != nil {
		log.Printf("Could not edit citizen admission reply: %v", err)
	}

	return true
}

// admitCitizen validates staff approval, current citizenship, server membership, and saved admission progress.
func (r *receptionService) admitCitizen(
	ctx context.Context,
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
	ownerID string,
) (string, error) {
	if r.store == nil || r.api == nil {
		return "Configure Appwrite and War Era before admitting citizens.", nil
	}

	settings, err := r.store.loadReceptionSettings(ctx, r.guildID)
	if err != nil {
		return "", err
	}

	if !receptionCitizenStaff(event.Member, settings, r.guildID) {
		return "Only reception staff can approve citizens.", nil
	}

	if !settings.CitizenEnabled {
		return "Citizen admission is awaiting server setup.", nil
	}

	if !validReceptionDiscordID(ownerID) {
		return "Select a server member.", nil
	}

	// Share the applicant lock with reception ticket and verification operations in this process.
	value, _ := r.locks.LoadOrStore(ownerID, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	if err := ctx.Err(); err != nil {
		return "", err
	}

	// Require an independently saved ownership link before checking the current player profile.
	link, err := r.store.loadReceptionAccountLink(
		ctx, r.guildID, ownerID,
	)
	if err != nil {
		return "", err
	}
	if link == nil {
		return "This member must prove ownership of their War Era account in reception first.", nil
	}

	// Always check current citizenship using a fresh player response.
	player, err := r.api.getReceptionPlayer(ctx, link.PlayerID)
	if err != nil {
		return "", err
	}

	if err := validateCitizenAccount(
		link, player, r.guildID, ownerID,
	); err != nil {
		return "", err
	}

	// Confirm the target is a human member of this server before assigning roles.
	member, err := s.GuildMember(
		r.guildID, ownerID, discordgo.WithContext(ctx),
	)
	if err != nil {
		return "", fmt.Errorf(
			"couldn't confirm server membership: %w", err,
		)
	}
	if member.User == nil ||
		member.User.ID != ownerID ||
		member.User.Bot {
		return "Select a human member of this server.", nil
	}

	roleIDs, err := r.validateCitizenSetup(ctx, s, settings)
	if err != nil {
		return "", err
	}

	// A previous foreign admission requires review of its existing access.
	var embassy receptionEmbassyAdmission
	foundEmbassy, err := r.store.readEmbassyState(
		ctx,
		feedRowID("embassy-member", r.guildID, ownerID),
		&embassy,
	)
	if err != nil {
		return "", err
	}
	if foundEmbassy && embassy.State != "revoked" {
		return "This member has a previous embassy admission. Staff must resolve its access before citizen admission.", nil
	}

	rowID := feedRowID("citizen-member", r.guildID, ownerID)

	var admission receptionCitizenAdmission
	found, err := r.store.readEmbassyState(ctx, rowID, &admission)
	if err != nil {
		return "", err
	}

	// Existing admissions must match this account and Unverified role before their role bundle is reapplied.
	if found {
		if admission.GuildID != r.guildID ||
			admission.OwnerID != ownerID ||
			admission.PlayerID != player.ID {
			return "", fmt.Errorf(
				"saved citizen admission has different account details; staff review is required",
			)
		}

		if admission.UnverifiedRoleID != settings.UnverifiedRoleID {
			return "", fmt.Errorf(
				"the Unverified role changed since this admission; staff review is required",
			)
		}

		// Reapply the current role bundle without another welcome post.
		admission.RoleIDs = roleIDs
	} else {
		text := settings.CitizenAnnouncementText
		if strings.TrimSpace(text) == "" {
			text = defaultCitizenAnnouncement
		}

		// Render only the supported placeholders and restrict announcement length before saving.
		text = strings.NewReplacer(
			"{mention}", "<@"+ownerID+">",
			"{player}", displayRegisteredUnitName(player.Username),
		).Replace(text)

		if len(text) > 1800 {
			return "", fmt.Errorf(
				"the rendered citizen announcement exceeds 1800 bytes",
			)
		}

		admission = receptionCitizenAdmission{
			GuildID:             r.guildID,
			OwnerID:             ownerID,
			PlayerID:            player.ID,
			ApprovedBy:          event.Member.User.ID,
			RoleIDs:             roleIDs,
			UnverifiedRoleID:    settings.UnverifiedRoleID,
			State:               "pending",
			AnnouncementChannel: settings.CitizenAnnouncementChannelID,
			AnnouncementText:    text,
			AnnouncementState:   "pending",
		}
	}

	// Show completed or partial progress on an existing ticket.
	defer func() {
		if err := r.refreshCitizenTicket(
			ctx, s, &admission,
		); err != nil {
			log.Printf(
				"Citizen admission ticket refresh failed for %s: %v",
				ownerID, err,
			)
		}
	}()

	// Persist progress independently of the ticket, which may later be deleted.
	save := func() error {
		_, err := r.store.writeEmbassyState(
			ctx, rowID, &admission, false,
		)
		return err
	}

	// Supply Discord and storage actions to the shared admission state-transition logic.
	warning, operationErr := finishCitizenAdmission(
		&admission,
		citizenAdmissionActions{
			save: save,

			addRole: func(id string) error {
				return s.GuildMemberRoleAdd(
					r.guildID, ownerID, id,
					discordgo.WithContext(ctx),
				)
			},

			removeUnverified: func() error {
				return s.GuildMemberRoleRemove(
					r.guildID,
					ownerID,
					admission.UnverifiedRoleID,
					discordgo.WithContext(ctx),
				)
			},

			// Only the admitted member may be pinged by the public welcome announcement.
			announce: func() (string, error) {
				message, err := s.ChannelMessageSendComplex(
					admission.AnnouncementChannel,
					&discordgo.MessageSend{
						Content: admission.AnnouncementText,
						AllowedMentions: &discordgo.MessageAllowedMentions{
							Users: []string{ownerID},
						},
					},
					discordgo.WithContext(ctx),
				)
				if err != nil {
					log.Printf(
						"Citizen announcement delivery unconfirmed for %s: %v",
						ownerID, err,
					)
					return "", err
				}
				return message.ID, nil
			},
		},
	)

	// Log applied admission for staff even when announcement delivery produces a warning.
	if admission.State == "admitted" {
		if _, err := s.ChannelMessageSendComplex(
			settings.LogChannelID,
			&discordgo.MessageSend{
				Content: fmt.Sprintf(
					"Citizen admission applied · <@%s> · War Era %s · Staff <@%s> · Roles %s",
					ownerID,
					displayRegisteredUnitName(player.Username),
					event.Member.User.ID,
					strings.Join(admission.RoleIDs, ", "),
				),
				AllowedMentions: &discordgo.MessageAllowedMentions{},
			},
			discordgo.WithContext(ctx),
		); err != nil {
			log.Printf("Citizen admission staff log failed: %v", err)
			warning += " The staff log couldn't be posted."
		}
	}

	if operationErr != nil {
		return "", operationErr
	}

	reply := "Citizen admission completed for <@" + ownerID +
		">. Configured citizen roles assigned and Unverified removed."

	if warning != "" {
		reply += "\n" + warning
	}

	return reply, nil
}

// validateCitizenAccount requires the matching verified ownership link and current Kenyan citizenship.
func validateCitizenAccount(
	link *receptionAccountLink,
	player receptionPlayer,
	guildID, ownerID string,
) error {
	if link == nil ||
		link.GuildID != guildID ||
		link.DiscordID != ownerID ||
		link.VerifiedAt.IsZero() ||
		link.PlayerID == "" ||
		link.PlayerID != player.ID {
		return fmt.Errorf(
			"a valid ownership-verified account link is required",
		)
	}

	if player.Country != kenyaFeedCountryID {
		return fmt.Errorf(
			"the linked player is not currently a Kenyan citizen in War Era",
		)
	}

	return nil
}

// Validate every configured role before changing membership.
func (r *receptionService) validateCitizenSetup(
	ctx context.Context,
	s *discordgo.Session,
	settings *receptionSettings,
) ([]string, error) {
	if !validReceptionDiscordID(settings.UnverifiedRoleID) ||
		!validReceptionDiscordID(settings.CitizenAnnouncementChannelID) ||
		len(settings.CitizenRoleIDs) == 0 ||
		len(settings.CitizenRoleIDs) > 10 {
		return nil, fmt.Errorf(
			"configure Unverified, an announcement channel, and one to ten citizen roles",
		)
	}

	// Resolve roles and the bot's highest role before checking every requested assignment or removal.
	roles, err := s.GuildRoles(r.guildID, discordgo.WithContext(ctx))
	if err != nil {
		return nil, err
	}

	byID := make(map[string]*discordgo.Role, len(roles))
	for _, role := range roles {
		byID[role.ID] = role
	}

	bot, err := s.GuildMember(
		r.guildID, s.State.User.ID, discordgo.WithContext(ctx),
	)
	if err != nil {
		return nil, err
	}

	highest := 0
	for _, id := range bot.Roles {
		if role := byID[id]; role != nil && role.Position > highest {
			highest = role.Position
		}
	}

	// Normalize a copy of the citizen bundle without changing the saved settings slice.
	roleIDs := slices.Clone(settings.CitizenRoleIDs)
	slices.Sort(roleIDs)
	roleIDs = slices.Compact(roleIDs)

	// Both assigned roles and the removed Unverified role must be ordinary roles below the bot.
	for _, id := range append(
		slices.Clone(roleIDs), settings.UnverifiedRoleID,
	) {
		role := byID[id]
		if !validReceptionDiscordID(id) ||
			role == nil ||
			role.Managed ||
			id == r.guildID ||
			role.Permissions&discordgo.PermissionAdministrator != 0 ||
			role.Position >= highest {
			return nil, fmt.Errorf(
				"role %s must be an ordinary role below Deep State, without Administrator",
				id,
			)
		}
	}

	// The citizen bundle must not reassign either onboarding role.
	if slices.Contains(roleIDs, settings.UnverifiedRoleID) ||
		slices.Contains(roleIDs, settings.DiplomatRoleID) {
		return nil, fmt.Errorf(
			"the citizen role bundle must exclude Unverified and Diplomat",
		)
	}

	// Announcements must target a text channel in this server.
	channel, err := s.Channel(
		settings.CitizenAnnouncementChannelID,
		discordgo.WithContext(ctx),
	)
	if err != nil {
		return nil, err
	}

	if channel.GuildID != r.guildID ||
		channel.Type != discordgo.ChannelTypeGuildText {
		return nil, fmt.Errorf(
			"select a citizen announcement text channel in this server",
		)
	}

	return roleIDs, nil
}

// Keep state transitions separate so failure and retry behavior can be tested.
type citizenAdmissionActions struct {
	save             func() error
	addRole          func(string) error
	removeUnverified func() error
	announce         func() (string, error)
}

// finishCitizenAdmission saves each stage before progressing, keeping Unverified until all citizen roles succeed.
func finishCitizenAdmission(
	admission *receptionCitizenAdmission,
	actions citizenAdmissionActions,
) (string, error) {
	admission.State = "pending"
	admission.RolesGranted = false

	if err := actions.save(); err != nil {
		return "", fmt.Errorf(
			"couldn't save admission before role changes: %w", err,
		)
	}

	// Stop on the first failed assignment; a retry can reapply roles already granted.
	for _, id := range admission.RoleIDs {
		if err := actions.addRole(id); err != nil {
			return "", fmt.Errorf(
				"role %s couldn't be assigned; earlier roles may be assigned, and Unverified was not removed: %w",
				id, err,
			)
		}
	}

	// Confirm the entire role bundle in storage before removing Unverified.
	admission.RolesGranted = true
	if err := actions.save(); err != nil {
		return "", fmt.Errorf(
			"citizen roles assigned, but progress couldn't be saved; Unverified was not removed: %w",
			err,
		)
	}

	if err := actions.removeUnverified(); err != nil {
		return "", fmt.Errorf(
			"citizen roles assigned, but Unverified removal couldn't be confirmed: %w",
			err,
		)
	}

	// Preserve the original approval time on retries after the role operations complete.
	admission.State = "admitted"
	if admission.ApprovedAt.IsZero() {
		admission.ApprovedAt = time.Now().UTC()
	}

	if err := actions.save(); err != nil {
		return "", fmt.Errorf(
			"roles completed, but final admission save failed: %w", err,
		)
	}

	// Sent or uncertain announcements are not resent automatically, preventing duplicate welcomes on retries.
	switch admission.AnnouncementState {
	case "sent":
		return "", nil

	case "sending":
		return "Announcement delivery is unconfirmed. Check the announcement channel; it will not be sent automatically again.", nil

	case "pending":
		// Record intent before sending to prevent duplicate posts after
		// a timeout or a restart with an uncertain delivery result.
		admission.AnnouncementState = "sending"
		if err := actions.save(); err != nil {
			return "", fmt.Errorf(
				"roles completed, but announcement preparation couldn't be saved: %w",
				err,
			)
		}

		id, err := actions.announce()
		if err != nil || id == "" {
			return "Announcement delivery is unconfirmed. Check the announcement channel; it will not be sent automatically again.", nil
		}

		admission.AnnouncementID = id
		admission.AnnouncementState = "sent"

		if err := actions.save(); err != nil {
			return "", fmt.Errorf(
				"announcement %s was sent, but its receipt couldn't be saved; check the announcement channel: %w",
				id, err,
			)
		}

		return "", nil

	default:
		return "Announcement state needs staff review; no announcement was sent.", nil
	}
}

// receptionCitizenField displays the ticket's compact admission snapshot when one exists.
func receptionCitizenField(
	ticket *receptionTicket,
) *discordgo.MessageEmbedField {
	admission := ticket.Citizen
	if admission == nil {
		return nil
	}

	value := "Admission pending. Unverified removal follows completion of all citizen role assignments."

	if admission.RolesGranted {
		value = "Citizen roles assigned. Unverified removal is awaiting confirmation."
	}

	if admission.State == "admitted" {
		value = fmt.Sprintf(
			"Citizen roles assigned · Unverified removed\nApproved by <@%s> · <t:%d:f>",
			admission.ApprovedBy,
			admission.ApprovedAt.Unix(),
		)
	}

	return &discordgo.MessageEmbedField{
		Name:  "Citizen admission",
		Value: value,
	}
}

// refreshCitizenTicket saves a display snapshot to an existing ticket and refreshes an open or closed card.
func (r *receptionService) refreshCitizenTicket(
	ctx context.Context,
	s *discordgo.Session,
	admission *receptionCitizenAdmission,
) error {
	rowID := feedRowID("reception-ticket", r.guildID, admission.OwnerID)

	var ticket receptionTicket
	found, err := r.store.readEmbassyState(ctx, rowID, &ticket)
	if err != nil || !found {
		return err
	}

	// Validate ticket ownership before attaching the independently saved admission progress.
	if ticket.GuildID != r.guildID ||
		ticket.OwnerID != admission.OwnerID {
		return fmt.Errorf("citizen ticket ownership mismatch")
	}

	ticket.Citizen = &receptionCitizenStatus{
		State:        admission.State,
		RolesGranted: admission.RolesGranted,
		ApprovedBy:   admission.ApprovedBy,
		ApprovedAt:   admission.ApprovedAt,
	}

	if err := r.store.saveReceptionTicket(ctx, rowID, ticket); err != nil {
		return err
	}

	if ticket.ChannelID != "" &&
		(ticket.Status == "open" || ticket.Status == "closed") {
		return r.ensureTicketControls(ctx, s, rowID, &ticket)
	}

	return nil
}
