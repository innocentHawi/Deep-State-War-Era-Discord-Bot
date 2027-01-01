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
	// Revisions invalidate stale confirmations; actor IDs preserve staff approval and revocation history.
	Revision   int64  `json:"revision,omitempty"`
	ApprovedBy string `json:"approved_by,omitempty"`
	RevokedBy  string `json:"revoked_by,omitempty"`
	// Reapplication is valid only for the current checked request.
	Reapplication bool `json:"-"`

	// Persist only the latest completed revocation as bounded history.
	LastRevocation *receptionEmbassyRevocation `json:"last_revocation,omitempty"`
}

// processReceptionEmbassy attempts automatic admission only for verified, eligible foreign applicants.
// Failures leave a pending result with a reason so the applicant or staff can retry.
func (r *receptionService) processReceptionEmbassy(
	ctx context.Context,
	s *discordgo.Session,
	ticket *receptionTicket,
) {
	// Require verified ownership and storage before looking up prior admission decisions.
	verification := ticket.Verification
	if verification == nil ||
		verification.State != "verified" ||
		verification.VerifiedAt.IsZero() ||
		r.store == nil {
		return
	}

	// Restore saved status even when the player no longer holds government office.
	var previous receptionEmbassyAdmission
	found, err := r.store.readEmbassyState(
		ctx,
		feedRowID("embassy-member", r.guildID, ticket.OwnerID),
		&previous,
	)
	if err != nil {
		verification.Embassy = &receptionEmbassyAdmission{
			State:  "pending",
			Reason: "Saved embassy status couldn't be checked. Retry shortly.",
		}
		log.Printf("Embassy status lookup failed: %v", err)
		return
	}

	if found {
		// Never attach an admission belonging to a different server, member, or player.
		if previous.GuildID != r.guildID ||
			previous.OwnerID != ticket.OwnerID ||
			previous.PlayerID != verification.PlayerID {
			verification.Embassy = &receptionEmbassyAdmission{
				State:  "pending",
				Reason: "Saved embassy ownership needs staff review.",
			}
			return
		}

		verification.Embassy = &previous

		// An incomplete revocation must finish before a new application.
		if previous.State == "revoking" {
			return
		}
	}

	if verification.Eligibility == nil ||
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

	// A completed revocation permits a new automatic application only with a fresh positive check.
	if found && previous.State == "revoked" {
		if !freshEmbassyReapplication(
			verification, time.Now().UTC(),
		) {
			verification.Embassy = &previous
			return
		}

		admission.Reapplication = true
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
	// Recheck eligibility before any storage or Discord operation.
	if admission.Reapplication &&
		!freshEmbassyReapplication(
			ticket.Verification, time.Now().UTC(),
		) {
		return fmt.Errorf(
			"a fresh positive government check is required before embassy reapplication",
		)
	}

	// The server-and-member key lets retries inspect an existing admission instead of replacing its identity.
	rowID := feedRowID("embassy-member", r.guildID, ticket.OwnerID)
	var previous receptionEmbassyAdmission
	found, err := r.store.readEmbassyState(ctx, rowID, &previous)
	if err != nil {
		return err
	}
	// Use the shared grant rules so automatic attempts preserve revocations and staff approval is explicit.
	allowed, err := embassyGrantAllowed(
		previous, *admission, found, settings.DiplomatRoleID,
	)
	if err != nil {
		return err
	}
	if !allowed {
		*admission = previous
		return nil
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
	if found &&
		previous.State != "revoked" &&
		previous.ChannelID != "" &&
		previous.ChannelID != channel.ID {
		return fmt.Errorf("the embassy channel changed; staff review is required")
	}

	// Save the intended channel and role before making Discord access changes.
	// Advance the revision when required and retain the recorded staff actors across refreshes.
	admission.Revision = embassyAdmissionRevision(
		previous, *admission, found,
	)
	// Retain revocation history without treating a fresh automatic application as prior staff approval.
	retainEmbassyHistory(previous, admission, found)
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

	// Announce a new embassy only after admission is saved; announcement failures do not undo access.
	if err := r.announceNewEmbassy(
		ctx, s, settings, admission, eligibility.CountryName,
	); err != nil {
		log.Printf(
			"Embassy admission completed but creation announcement needs attention: %v",
			err,
		)
	}

	// Log new automatic admissions only; staff actions write their own actor-aware log.
	if admission.ApprovedBy == "" &&
		(!found || previous.State != "admitted") {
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

// receptionEmbassyText describes saved access, staff decisions, or partial progress with the appropriate retry path.
func receptionEmbassyText(admission *receptionEmbassyAdmission) string {
	switch admission.State {
	case "admitted":
		text := "**Embassy access granted** · <#" +
			admission.ChannelID +
			">\nDiplomat assigned · Unverified removed."

		if admission.ApprovedBy != "" {
			text += "\nStaff approval · <@" + admission.ApprovedBy + ">"
		}
		return text

	case "revoked":
		return "**Delegate access revoked** · Staff <@" +
			admission.RevokedBy +
			">\nSubmit your linked account again to apply. Current citizenship and government office will be checked."

	case "revoking":
		return "**Revocation incomplete**\nStaff must retry /deepstate embassy revoke. Automatic admission is blocked."
	}

	// Report confirmed steps without implying that a pending admission completed.
	progress := "**Embassy admission pending**"

	if admission.AccessGranted {
		progress += "\nChannel access confirmed."
	}
	if admission.DiplomatGranted {
		progress += "\nDiplomat role confirmed."
	}

	if admission.ApprovedBy != "" {
		return progress + "\n" + admission.Reason +
			"\nStaff can retry /deepstate embassy admit."
	}

	return progress + "\n" + admission.Reason +
		"\nSubmit the account form again to retry."
}
