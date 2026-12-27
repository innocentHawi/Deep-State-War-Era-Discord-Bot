package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"
)

// embassyChannelName combines a country flag, separator, and styled country name.
func embassyChannelName(countryName, countryCode string) (string, error) {
	// Require two ASCII letters before converting the country code to regional-indicator runes.
	code := strings.ToUpper(strings.TrimSpace(countryCode))
	if len(code) != 2 || code[0] < 'A' || code[0] > 'Z' ||
		code[1] < 'A' || code[1] > 'Z' {
		return "", fmt.Errorf("the country needs a two-letter code for its flag")
	}

	countryName = strings.TrimSpace(countryName)
	if countryName == "" {
		return "", fmt.Errorf("the embassy needs a country name")
	}

	// Each code letter becomes one regional indicator; the pair displays as a flag.
	var name strings.Builder
	name.WriteRune('\U0001F1E6' + rune(code[0]-'A'))
	name.WriteRune('\U0001F1E6' + rune(code[1]-'A'))
	name.WriteString("︱")

	// Join words with hyphens and style Latin letters as mathematical bold.
	for _, character := range strings.Join(strings.Fields(countryName), "-") {
		switch {
		case character >= 'A' && character <= 'Z':
			name.WriteRune('𝐀' + character - 'A')
		case character >= 'a' && character <= 'z':
			name.WriteRune('𝐚' + character - 'a')
		default:
			name.WriteRune(character)
		}
	}

	// Count Unicode characters rather than UTF-8 bytes when checking the name length.
	result := name.String()
	if len([]rune(result)) > 100 {
		return "", fmt.Errorf("the generated embassy name exceeds Discord's channel name limit")
	}
	return result, nil
}

// embassyTemplate validates Discord resources and builds a private text-channel template.
// It returns creation data without creating a channel or assigning the Diplomat role.
func (r *receptionService) embassyTemplate(
	ctx context.Context,
	s *discordgo.Session,
	settings *receptionSettings,
	country warEraCountry,
) (discordgo.GuildChannelCreateData, error) {
	var template discordgo.GuildChannelCreateData

	name, err := embassyChannelName(country.Name, country.Code)
	if err != nil {
		return template, err
	}

	// Confirm the configured parent is a category in this server.
	category, err := s.Channel(
		settings.EmbassyCategoryID, discordgo.WithContext(ctx),
	)
	if err != nil {
		return template, err
	}
	if category.GuildID != r.guildID ||
		category.Type != discordgo.ChannelTypeGuildCategory {
		return template, fmt.Errorf("the embassy category must belong to this server")
	}

	// Index server roles for the Diplomat and default-access role checks.
	roles, err := s.GuildRoles(r.guildID, discordgo.WithContext(ctx))
	if err != nil {
		return template, err
	}
	roleByID := make(map[string]*discordgo.Role, len(roles))
	for _, role := range roles {
		roleByID[role.ID] = role
	}

	// Diplomat must be an ordinary role and must not grant Administrator permission.
	diplomat := roleByID[settings.DiplomatRoleID]
	if diplomat == nil || diplomat.Managed || diplomat.ID == r.guildID {
		return template, fmt.Errorf("configure an ordinary assignable Diplomat role")
	}
	if diplomat.Permissions&discordgo.PermissionAdministrator != 0 {
		return template, fmt.Errorf("the Diplomat role must have Administrator disabled")
	}

	// The bot's highest role must be above Diplomat for role assignment in a later step.
	bot, err := s.GuildMember(
		r.guildID, s.State.User.ID, discordgo.WithContext(ctx),
	)
	if err != nil {
		return template, err
	}
	highest := 0
	for _, roleID := range bot.Roles {
		if role := roleByID[roleID]; role != nil && role.Position > highest {
			highest = role.Position
		}
	}
	if diplomat.Position >= highest {
		return template, fmt.Errorf("move Deep State's role above the Diplomat role")
	}

	// Unverified must be an ordinary, distinct role below the bot so onboarding can remove it.
	unverified := roleByID[settings.UnverifiedRoleID]
	if unverified == nil || unverified.Managed ||
		unverified.ID == r.guildID ||
		unverified.ID == diplomat.ID {
		return template, fmt.Errorf(
			"configure an ordinary Unverified role distinct from Diplomat",
		)
	}
	if unverified.Position >= highest {
		return template, fmt.Errorf(
			"move Deep State's role above the Unverified role",
		)
	}

	access := int64(discordgo.PermissionViewChannel |
		discordgo.PermissionSendMessages |
		discordgo.PermissionReadMessageHistory)

	// Hide the channel from @everyone and explicitly allow the bot to participate.
	overwrites := []*discordgo.PermissionOverwrite{
		{
			ID:   r.guildID,
			Type: discordgo.PermissionOverwriteTypeRole,
			Deny: discordgo.PermissionViewChannel,
		},
		{
			ID:    s.State.User.ID,
			Type:  discordgo.PermissionOverwriteTypeMember,
			Allow: access,
		},
	}

	// Grant each valid staff role access once; Diplomat alone must not expose every embassy.
	seen := make(map[string]bool)
	for _, roleID := range settings.EmbassyStaffRoleIDs {
		if roleID == r.guildID || roleID == settings.DiplomatRoleID ||
			roleByID[roleID] == nil {
			return template, fmt.Errorf("a default embassy role is missing, everyone, or Diplomat")
		}
		if seen[roleID] {
			continue
		}
		seen[roleID] = true
		overwrites = append(overwrites, &discordgo.PermissionOverwrite{
			ID:    roleID,
			Type:  discordgo.PermissionOverwriteTypeRole,
			Allow: access,
		})
	}

	// Return the generated name, existing category, and explicit private access overrides.
	template = discordgo.GuildChannelCreateData{
		Name:                 name,
		Type:                 discordgo.ChannelTypeGuildText,
		ParentID:             settings.EmbassyCategoryID,
		PermissionOverwrites: overwrites,
	}
	return template, nil
}
