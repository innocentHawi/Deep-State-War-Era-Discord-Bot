package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// receptionEmbassyAdmission records the account mapping and confirmed steps of embassy admission.
type receptionEmbassyAdmission struct {
	GuildID         string `json:"guild_id"`
	OwnerID         string `json:"owner_id"`
	PlayerID        string `json:"player_id"`
	CountryID       string `json:"country_id"`
	ChannelID       string `json:"channel_id,omitempty"`
	RoleID          string `json:"role_id,omitempty"`
	State           string `json:"state"`
	AccessGranted   bool   `json:"access_granted"`
	DiplomatGranted bool   `json:"diplomat_granted"`
	Reason          string `json:"reason,omitempty"`
}

// processReceptionEmbassy attempts automatic admission only for verified, eligible foreign applicants.
// Failures leave a pending result with a reason so the applicant or staff can retry.
func (r *receptionService) processReceptionEmbassy(
	ctx context.Context,
	s *discordgo.Session,
	ticket *receptionTicket,
) {
	// Require completed ownership verification, a positive eligibility result, and non-Kenyan citizenship.
	verification := ticket.Verification
	if verification == nil || verification.State != "verified" ||
		verification.VerifiedAt.IsZero() ||
		verification.Eligibility == nil ||
		verification.Eligibility.State != "eligible" ||
		verification.CountryID == kenyaFeedCountryID {
		return
	}

	// Attach the current attempt to the ticket so its progress can appear in verification replies.
	admission := &receptionEmbassyAdmission{
		GuildID:   r.guildID,
		OwnerID:   ticket.OwnerID,
		PlayerID:  verification.PlayerID,
		CountryID: verification.CountryID,
		State:     "pending",
	}
	verification.Embassy = admission

	// Reload current embassy configuration before granting any Discord permissions.
	settings, err := r.store.loadReceptionSettings(ctx, r.guildID)
	if err != nil {
		admission.Reason = "Embassy settings couldn't be loaded."
		log.Printf("Embassy settings lookup failed: %v", err)
		return
	}
	if !settings.EmbassyEnabled {
		admission.Reason = "Automatic embassy admission is awaiting server setup."
		return
	}

	// Share the country lock with embassy registration to serialize local mapping changes.
	value, _ := r.locks.LoadOrStore(
		"embassy:"+verification.CountryID, &sync.Mutex{},
	)
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	// Require a government check from the last two minutes, including time spent waiting for the lock.
	age := time.Since(verification.Eligibility.CheckedAt)
	if age < 0 || age > 2*time.Minute {
		admission.Reason = "The government check needs refreshing. Submit the account form again."
		return
	}

	if err := r.grantEmbassyAdmission(ctx, s, settings, ticket, admission); err != nil {
		admission.State = "pending"
		admission.Reason = err.Error()
		log.Printf("Embassy admission failed for %s: %v", ticket.OwnerID, err)
	}
}

// grantEmbassyAdmission saves progress, grants individual channel access, then assigns Diplomat.
func (r *receptionService) grantEmbassyAdmission(
	ctx context.Context,
	s *discordgo.Session,
	settings *receptionSettings,
	ticket *receptionTicket,
	admission *receptionEmbassyAdmission,
) error {
	// The server-and-member key lets retries inspect an existing admission instead of replacing its identity.
	rowID := feedRowID("embassy-member", r.guildID, ticket.OwnerID)
	var previous receptionEmbassyAdmission
	found, err := r.store.readEmbassyState(ctx, rowID, &previous)
	if err != nil {
		return err
	}
	// Account, country, and role changes require staff review rather than automatic reassignment.
	if found {
		if previous.GuildID != r.guildID || previous.OwnerID != ticket.OwnerID ||
			previous.PlayerID != admission.PlayerID {
			return fmt.Errorf("the saved admission has different account details; staff review is required")
		}
		if previous.CountryID != admission.CountryID {
			return fmt.Errorf("a previous admission belongs to another country; staff review is required")
		}
		if previous.RoleID != "" && previous.RoleID != settings.DiplomatRoleID {
			return fmt.Errorf("the Diplomat role changed; staff review is required")
		}
	}

	// Reuse or create the country embassy using the freshly checked country name and code.
	eligibility := ticket.Verification.Eligibility
	channel, err := r.getOrCreateEmbassy(ctx, s, settings, warEraCountry{
		ID:   admission.CountryID,
		Name: eligibility.CountryName,
		Code: eligibility.CountryCode,
	})
	if err != nil {
		return err
	}
	if found && previous.ChannelID != "" && previous.ChannelID != channel.ID {
		return fmt.Errorf("the embassy channel changed; staff review is required")
	}

	// Save the intended channel and role before making Discord access changes.
	admission.ChannelID = channel.ID
	admission.RoleID = settings.DiplomatRoleID
	if _, err := r.store.writeEmbassyState(ctx, rowID, admission, false); err != nil {
		return fmt.Errorf("admission couldn't be saved before granting access: %w", err)
	}

	access := int64(discordgo.PermissionViewChannel |
		discordgo.PermissionSendMessages |
		discordgo.PermissionReadMessageHistory)

	// Preserve unrelated permissions in an existing member override while enabling embassy participation.
	var allow, deny int64
	for _, overwrite := range channel.PermissionOverwrites {
		if overwrite.Type == discordgo.PermissionOverwriteTypeMember &&
			overwrite.ID == ticket.OwnerID {
			allow, deny = overwrite.Allow, overwrite.Deny
			break
		}
	}
	allow |= access
	deny &^= access

	// Grant access to this embassy individually; Diplomat is not used to expose every embassy.
	if err := s.ChannelPermissionSet(
		channel.ID, ticket.OwnerID, discordgo.PermissionOverwriteTypeMember,
		allow, deny, discordgo.WithContext(ctx),
	); err != nil {
		return fmt.Errorf("embassy channel access couldn't be confirmed: %w", err)
	}
	// Record confirmed channel access before attempting the server-wide Diplomat role assignment.
	admission.AccessGranted = true

	if _, err := r.store.writeEmbassyState(ctx, rowID, admission, false); err != nil {
		return fmt.Errorf("channel access granted, but progress couldn't be saved: %w", err)
	}

	// Assign the configured role only after channel access and its progress record succeed.
	if err := s.GuildMemberRoleAdd(
		r.guildID, ticket.OwnerID, settings.DiplomatRoleID,
		discordgo.WithContext(ctx),
	); err != nil {
		return fmt.Errorf("channel access granted, but Diplomat role assignment couldn't be confirmed: %w", err)
	}
	// Save confirmed access and role assignment before removing Unverified.
	admission.DiplomatGranted = true
	if _, err := r.store.writeEmbassyState(
		ctx, rowID, admission, false,
	); err != nil {
		return fmt.Errorf(
			"access and Diplomat granted, but progress couldn't be saved: %w",
			err,
		)
	}

	// Complete onboarding only after both access and Diplomat succeed.
	if err := s.GuildMemberRoleRemove(
		r.guildID,
		ticket.OwnerID,
		settings.UnverifiedRoleID,
		discordgo.WithContext(ctx),
	); err != nil {
		return fmt.Errorf(
			"access and Diplomat granted, but Unverified removal couldn't be confirmed: %w",
			err,
		)
	}

	admission.State = "admitted"

	if _, err := r.store.writeEmbassyState(ctx, rowID, admission, false); err != nil {
		return fmt.Errorf("access and role granted, but completion couldn't be saved: %w", err)
	}

	// Log newly completed admissions without repeating the log on a previously admitted retry.
	if !found || previous.State != "admitted" {
		if _, err := s.ChannelMessageSendComplex(settings.LogChannelID, &discordgo.MessageSend{
			Content: fmt.Sprintf(
				"Embassy admission · <@%s> · %s · <#%s>",
				ticket.OwnerID,
				displayRegisteredUnitName(eligibility.CountryName),
				channel.ID,
			),
			AllowedMentions: &discordgo.MessageAllowedMentions{},
		}, discordgo.WithContext(ctx)); err != nil {
			log.Printf("Embassy admission completed but staff log failed: %v", err)
		}
	}
	return nil
}

// receptionEmbassyText formats a completed admission or the confirmed progress and retry guidance.
func receptionEmbassyText(admission *receptionEmbassyAdmission) string {
	if admission.State == "admitted" {
		return "**Embassy access granted** · <#" + admission.ChannelID +
			">\nDiplomat role assigned."
	}

	progress := "**Embassy admission pending**"
	if admission.AccessGranted {
		progress += "\nChannel access confirmed."
	}
	if admission.DiplomatGranted {
		progress += "\nDiplomat role confirmed."
	}
	return progress + "\n" + admission.Reason +
		"\nSubmit the account form again to retry."
}
