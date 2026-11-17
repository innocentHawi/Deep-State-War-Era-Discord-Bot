package main

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/bwmarrin/discordgo"
)

// joinRoleSnapshot holds a complete role list that is not modified after publication.
type joinRoleSnapshot struct {
	ids []string
}

// joinRoleStore serializes edits while allowing joins to read the last published list.
type joinRoleStore struct {
	writeMu sync.Mutex
	current atomic.Pointer[joinRoleSnapshot]
}

// snapshot returns the current list and whether settings have been loaded successfully.
// Callers must treat the returned slice as read-only.
func (store *joinRoleStore) snapshot() ([]string, bool) {
	current := store.current.Load()
	if current == nil {
		return nil, false
	}
	return current.ids, true
}

// change adds or removes a role from the saved list and reports whether it changed.
// Set add to true to include the role, or false to remove it.
func (store *joinRoleStore) change(
	ctx context.Context,
	artwork *appwriteArtwork,
	guildID, roleID string,
	add bool,
) (bool, error) {
	// Keep the load, edit, save, and publication together so local admin edits cannot overlap.
	store.writeMu.Lock()
	defer store.writeMu.Unlock()

	ids, err := artwork.loadJoinRoleIDs(ctx, guildID)
	if err != nil {
		return false, err
	}
	// Skip saving when the role's membership already matches the requested state.
	present := slices.Contains(ids, roleID)
	if present == add {
		// Publish the freshly loaded list even when no change is needed.
		store.current.Store(&joinRoleSnapshot{ids: ids})
		return false, nil
	}

	if add {
		ids = append(ids, roleID)
	} else {
		// Remove all occurrences of the selected role ID.
		ids = slices.DeleteFunc(ids, func(id string) bool {
			return id == roleID
		})
	}

	if err := artwork.saveJoinRoleIDs(ctx, guildID, ids); err != nil {
		return false, err
	}

	// Publish only after saving succeeds; joins keep using the previous snapshot during the save.
	store.current.Store(&joinRoleSnapshot{ids: ids})
	return true, nil
}

// roleCommandGroup defines /deepstate roles list, add, and remove for managing automatic join roles.
func roleCommandGroup() *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{
		Type:        discordgo.ApplicationCommandOptionSubCommandGroup,
		Name:        "roles",
		Description: "Manage automatic join roles",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "list",
				Description: "Show the roles assigned to new members",
			},
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "add",
				Description: "Assign this role automatically to new members",
				Options: []*discordgo.ApplicationCommandOption{
					// Let Discord provide a role picker and resolved role metadata.
					{
						Type:        discordgo.ApplicationCommandOptionRole,
						Name:        "role",
						Description: "Choose a starter role",
						Required:    true,
					},
				},
			},
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "remove",
				Description: "Stop assigning this role to new members",
				Options: []*discordgo.ApplicationCommandOption{
					// Use Discord's role picker to select an entry to remove from the join list.
					{
						Type:        discordgo.ApplicationCommandOptionRole,
						Name:        "role",
						Description: "Choose a role to remove from the join list",
						Required:    true,
					},
				},
			},
		},
	}
}

// onRoleCommand lets administrators list, add, or remove automatic join roles.
func onRoleCommand(
	session *discordgo.Session,
	event *discordgo.InteractionCreate,
	guildID string,
	store *joinRoleStore,
	artwork *appwriteArtwork,
) {
	// Ignore other servers and events that are not application commands.
	if event.GuildID != guildID || event.Type != discordgo.InteractionApplicationCommand {
		return
	}

	// Check the /deepstate roles path and supported action before responding.
	command := event.ApplicationCommandData()
	if command.Name != "deepstate" || len(command.Options) != 1 {
		return
	}

	group := command.Options[0]
	if group.Name != "roles" || len(group.Options) != 1 {
		return
	}
	action := group.Options[0]
	if action.Name != "list" && action.Name != "add" && action.Name != "remove" {
		return
	}
	// A missing snapshot means settings are unavailable, rather than merely empty.
	roleIDs, loaded := store.snapshot()

	// Keep the reply private and display role mentions without pinging those roles.
	reply := &discordgo.InteractionResponseData{
		Flags:           discordgo.MessageFlagsEphemeral,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}

	// Check administrator access before revealing the settings or their load status.
	switch {
	case event.Member == nil || event.Member.Permissions&discordgo.PermissionAdministrator == 0:
		reply.Content = "You need Administrator permission to manage join roles."
	case action.Name == "add", action.Name == "remove":
		// Resolve the selected role ID to the role details supplied by Discord.
		var role *discordgo.Role
		if option := action.GetOption("role"); option != nil && command.Resolved != nil {
			id, _ := option.Value.(string)
			role = command.Resolved.Roles[id]
		}

		// Apply starter-role restrictions only to additions so existing entries can be removed.
		switch {
		case artwork == nil:
			reply.Content = "Join-role settings are unavailable. Check the Appwrite configuration."
		case role == nil:
			reply.Content = "Choose a server role."
		case action.Name == "add" && (role.ID == guildID || role.Managed):
			reply.Content = "Choose a regular server role."
		case action.Name == "add" &&
			role.Permissions&(discordgo.PermissionAdministrator|discordgo.PermissionManageRoles) != 0:
			reply.Content = "Choose a starter role without Administrator or Manage Roles permission."
		default:
			changeJoinRole(session, event.Interaction, store, artwork, guildID, role.ID, action.Name)
			return
		}
	case !loaded:
		reply.Content = "Join-role settings are unavailable. Check the Appwrite configuration and startup logs."
	case len(roleIDs) == 0:
		reply.Content = "No automatic join roles are configured."
	default:
		// Display each configured ID as a Discord role mention for easier identification.
		var list strings.Builder
		fmt.Fprintf(&list, "**Automatic join roles (%d)**", len(roleIDs))
		for _, roleID := range roleIDs {
			fmt.Fprintf(&list, "\n- <@&%s>", roleID)
		}
		reply.Content = list.String()

		// Attach the complete ID list if the inline response exceeds 2,000 bytes.
		if len(reply.Content) > 2000 {
			reply.Content = fmt.Sprintf("**Automatic join roles (%d)**\nThe full list of role IDs is attached.", len(roleIDs))
			reply.Files = []*discordgo.File{
				{
					Name:   "join-role-ids.txt",
					Reader: strings.NewReader(strings.Join(roleIDs, "\n") + "\n"),
				},
			}
		}
	}

	// Send the private response and log any Discord delivery failure.
	if err := session.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: reply,
	}); err != nil {
		log.Printf("Could not reply to roles list: %v", err)
	}
}

// changeJoinRole acknowledges add or remove privately before saving settings in Appwrite.
func changeJoinRole(
	session *discordgo.Session,
	interaction *discordgo.Interaction,
	store *joinRoleStore,
	artwork *appwriteArtwork,
	guildID, roleID, action string,
) {
	// Defer the reply so Appwrite requests do not delay Discord's acknowledgement.
	if err := session.InteractionRespond(interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral},
	}); err != nil {
		log.Printf("Could not acknowledge roles %s: %v", action, err)
		return
	}

	// The store serializes edits and publishes the saved role list for future joins.
	var content string
	changed, err := store.change(context.Background(), artwork, guildID, roleID, action == "add")
	switch {
	case err != nil:
		log.Printf("Could not confirm join-role %s for %s: %v", action, guildID, err)
		content = "Deep State couldn't confirm the save. Try the command again."
	case changed && action == "add":
		content = fmt.Sprintf("Added <@&%s> to the automatic join roles.", roleID)
	case changed:
		content = fmt.Sprintf("Removed <@&%s> from the automatic join roles.", roleID)
	case action == "add":
		content = fmt.Sprintf("<@&%s> is already an automatic join role.", roleID)
	default:
		content = fmt.Sprintf("<@&%s> was already absent from the automatic join list.", roleID)
	}

	// Replace the private acknowledgement with the result, without pinging the role.
	if _, err := session.InteractionResponseEdit(interaction, &discordgo.WebhookEdit{
		Content:         &content,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}); err != nil {
		log.Printf("Could not reply to roles %s: %v", action, err)
	}
}
