package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Default wording is used when the saved template is blank; country and member placeholders are replaced before sending.
const defaultEmbassyAnnouncement = "**{country} embassy is now open.**\nWelcome, {member}.\nThis channel connects Kenya’s representatives and the {country} delegation."

// Keep persistence and delivery callbacks separate so announcement retries can be tested without external services.
type embassyAnnouncementActions struct {
	save func() error
	send func() (string, error)
}

// finishEmbassyAnnouncement sends only pending bot-created openings and records their delivery receipt.
func finishEmbassyAnnouncement(
	record *receptionEmbassy,
	actions embassyAnnouncementActions,
) error {
	// Existing registered embassies and completed announcements remain quiet.
	if !record.CreatedByBot || record.AnnouncementState == "sent" {
		return nil
	}

	// Uncertain delivery requires review rather than automatically repeating a channel-wide ping.
	if record.AnnouncementState != "pending" {
		return fmt.Errorf(
			"embassy announcement delivery needs staff review; check the channel before any resend",
		)
	}

	// Save intent before sending to prevent blind duplicate pings.
	record.AnnouncementState = "sending"
	if err := actions.save(); err != nil {
		return fmt.Errorf(
			"couldn't save embassy announcement intent: %w", err,
		)
	}

	messageID, err := actions.send()
	if err != nil {
		return fmt.Errorf(
			"embassy announcement delivery is unconfirmed; check the channel: %w",
			err,
		)
	}
	if messageID == "" {
		return fmt.Errorf(
			"embassy announcement returned no message ID; check the channel",
		)
	}

	// Persist the confirmed Discord message ID; a failed receipt save leaves the stored sending intent.
	record.AnnouncementID = messageID
	record.AnnouncementState = "sent"

	if err := actions.save(); err != nil {
		return fmt.Errorf(
			"embassy announcement %s sent, but receipt save failed: %w",
			messageID, err,
		)
	}

	return nil
}

// Called while the existing country admission lock is held.
func (r *receptionService) announceNewEmbassy(
	ctx context.Context,
	s *discordgo.Session,
	settings *receptionSettings,
	admission *receptionEmbassyAdmission,
	countryName string,
) error {
	rowID := feedRowID(
		"embassy-country", r.guildID, admission.CountryID,
	)

	// Reload the country mapping and require it to match the admitted member's destination.
	var record receptionEmbassy
	found, err := r.store.readEmbassyState(ctx, rowID, &record)
	if err != nil {
		return err
	}

	if !found ||
		record.GuildID != r.guildID ||
		record.CountryID != admission.CountryID ||
		record.ChannelID != admission.ChannelID {
		return fmt.Errorf(
			"embassy announcement mapping is missing or mismatched",
		)
	}

	if !record.CreatedByBot || record.AnnouncementState == "sent" {
		return nil
	}
	if record.AnnouncementState != "pending" {
		return fmt.Errorf(
			"embassy announcement delivery needs staff review; check the channel before any resend",
		)
	}

	// Recheck the destination before posting a channel-wide mention.
	channel, err := s.Channel(
		record.ChannelID, discordgo.WithContext(ctx),
	)
	if err != nil {
		return err
	}
	if err := r.validateEmbassyChannel(settings, channel); err != nil {
		return err
	}

	// Use the configured template or its default, rendering only the supported placeholders.
	wording := settings.EmbassyAnnouncementText
	if strings.TrimSpace(wording) == "" {
		wording = defaultEmbassyAnnouncement
	}

	wording = strings.NewReplacer(
		"{country}", displayRegisteredUnitName(countryName),
		"{member}", "<@"+admission.OwnerID+">",
	).Replace(wording)

	if len(wording) > 3500 {
		return fmt.Errorf("embassy announcement exceeds 3500 bytes")
	}

	return finishEmbassyAnnouncement(
		&record,
		embassyAnnouncementActions{
			save: func() error {
				_, err := r.store.writeEmbassyState(
					ctx, rowID, record, false,
				)
				return err
			},
			// Send the channel-wide mention with the opening embed only after admission has completed.
			send: func() (string, error) {
				message, err := s.ChannelMessageSendComplex(
					record.ChannelID,
					&discordgo.MessageSend{
						Content: "@everyone",
						Embeds: []*discordgo.MessageEmbed{
							{
								Title:       countryName + " Embassy",
								Description: wording,
								Color:       0x2ECC71,
								Timestamp: time.Now().UTC().Format(
									time.RFC3339,
								),
								Footer: &discordgo.MessageEmbedFooter{
									Text: "Republic of Kenya · Diplomatic reception",
								},
							},
						},
						AllowedMentions: &discordgo.MessageAllowedMentions{
							Parse: []discordgo.AllowedMentionType{
								discordgo.AllowedMentionTypeEveryone,
							},
						},
					},
					discordgo.WithContext(ctx),
				)
				if err != nil {
					return "", err
				}
				if message == nil || message.ID == "" {
					return "", fmt.Errorf(
						"Discord returned no announcement message ID",
					)
				}

				return message.ID, nil
			},
		},
	)
}
