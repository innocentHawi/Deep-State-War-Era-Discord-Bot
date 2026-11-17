package main

import (
	"log"
	"slices"
	"strings"

	"github.com/bwmarrin/discordgo"
)

// onJoinRoles assigns the configured roles to a human member joining the selected server.
func onJoinRoles(
	session *discordgo.Session,
	event *discordgo.GuildMemberAdd,
	guildID string,
	roleIDs []string,
) {
	// Skip incomplete member details, other servers, and bot accounts.
	member := event.Member
	if member == nil || member.GuildID != guildID || member.User == nil || member.User.Bot {
		return
	}

	for _, value := range roleIDs {
		// Allow surrounding whitespace in configured IDs and skip blank or already-held roles.
		roleID := strings.TrimSpace(value)
		if roleID == "" || slices.Contains(member.Roles, roleID) {
			continue
		}

		// Assign each role separately. The bot needs Manage Roles permission and
		// a role above the target role in Discord's role hierarchy.
		if err := session.GuildMemberRoleAdd(guildID, member.User.ID, roleID); err != nil {
			// Log a failed assignment and continue trying the remaining roles.
			log.Printf("Could not assign join role %s to member %s: %v", roleID, member.User.ID, err)
		}
	}
}
