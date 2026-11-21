package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bwmarrin/discordgo"
)

type battleAccessSnapshot struct {
	roleID string
}

type battleAccessStore struct {
	writeMu sync.Mutex
	current atomic.Pointer[battleAccessSnapshot]
}

func isBattleAdministrator(member *discordgo.Member) bool {
	return member != nil &&
		member.Permissions&discordgo.PermissionAdministrator != 0
}

func (store *battleAccessStore) allows(member *discordgo.Member) bool {
	if isBattleAdministrator(member) {
		return true
	}
	if member == nil || store == nil {
		return false
	}

	settings := store.current.Load()
	return settings != nil &&
		settings.roleID != "" &&
		slices.Contains(member.Roles, settings.roleID)
}

// Publish the new role only after Appwrite confirms the save.
func (store *battleAccessStore) save(
	ctx context.Context,
	artwork *appwriteArtwork,
	guildID, roleID string,
) error {
	store.writeMu.Lock()
	defer store.writeMu.Unlock()

	if err := artwork.saveBattleAccessRole(ctx, guildID, roleID); err != nil {
		return err
	}

	store.current.Store(&battleAccessSnapshot{roleID: roleID})
	return nil
}

func (artwork *appwriteArtwork) loadBattleAccessRole(
	ctx context.Context,
	guildID string,
) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	endpoint := artwork.battleSettingsRowsURL + "/" + url.PathEscape(guildID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}

	req.Header.Set("X-Appwrite-Project", artwork.projectID)
	req.Header.Set("X-Appwrite-Key", artwork.apiKey)

	res, err := artwork.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()

	decoder := json.NewDecoder(io.LimitReader(res.Body, 64<<10))

	switch res.StatusCode {
	case http.StatusOK:
		var row struct {
			RoleID string `json:"access_role_id"`
		}
		if err := decoder.Decode(&row); err != nil {
			return "", fmt.Errorf("decode battle settings: %w", err)
		}
		return row.RoleID, nil

	case http.StatusNotFound:
		var detail struct {
			Type string `json:"type"`
		}
		if err := decoder.Decode(&detail); err == nil &&
			detail.Type == "row_not_found" {
			return "", nil
		}
	}

	return "", fmt.Errorf(
		"Appwrite battle settings lookup returned HTTP %d",
		res.StatusCode,
	)
}

func (artwork *appwriteArtwork) saveBattleAccessRole(
	ctx context.Context,
	guildID, roleID string,
) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	body, err := json.Marshal(map[string]any{
		"data": map[string]string{
			"access_role_id": roleID,
		},
	})
	if err != nil {
		return err
	}

	endpoint := artwork.battleSettingsRowsURL + "/" + url.PathEscape(guildID)
	req, err := http.NewRequestWithContext(
		ctx, http.MethodPut, endpoint, bytes.NewReader(body),
	)
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Appwrite-Project", artwork.projectID)
	req.Header.Set("X-Appwrite-Key", artwork.apiKey)

	res, err := artwork.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK &&
		res.StatusCode != http.StatusCreated {
		return fmt.Errorf(
			"Appwrite battle settings save returned HTTP %d",
			res.StatusCode,
		)
	}
	return nil
}

// Omitting role shows the current setting; selecting one replaces it.
func battleAccessCommand() *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{
		Type:        discordgo.ApplicationCommandOptionSubCommand,
		Name:        "access",
		Description: "Administrator: show or choose the role allowed to use battle reports",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionRole,
				Name:        "role",
				Description: "Role allowed to use battle reports",
			},
		},
	}
}

func onBattleAccessCommand(
	session *discordgo.Session,
	event *discordgo.InteractionCreate,
	guildID string,
	artwork *appwriteArtwork,
	store *battleAccessStore,
) {
	if event.GuildID != guildID ||
		event.Type != discordgo.InteractionApplicationCommand {
		return
	}

	data := event.ApplicationCommandData()
	if data.Name != "deepstate" || len(data.Options) != 1 {
		return
	}

	group := data.Options[0]
	if group.Name != "battle" || len(group.Options) != 1 {
		return
	}

	action := group.Options[0]
	if action.Name != "access" {
		return
	}

	admin := isBattleAdministrator(event.Member)
	response := &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: "You need Administrator permission to configure battle access.",
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	}

	if admin {
		response.Type = discordgo.InteractionResponseDeferredChannelMessageWithSource
		response.Data.Content = ""
	}

	if err := session.InteractionRespond(event.Interaction, response); err != nil {
		log.Printf("Could not acknowledge battle access command: %v", err)
		return
	}
	if !admin {
		return
	}

	var reply string

	if len(action.Options) == 0 {
		settings := store.current.Load()
		switch {
		case settings == nil:
			reply = "Battle settings could not be loaded. Check the bot logs, or select a role to save the setting."
		case settings.roleID == "":
			reply = "No battle-access role is selected. Currently, only administrators can request reports."
		default:
			reply = fmt.Sprintf(
				"Battle-access role: <@&%s>.\nAdministrators also have access.",
				settings.roleID,
			)
		}
	} else {
		var selected *discordgo.Role

		for _, option := range action.Options {
			if option.Name == "role" &&
				option.Type == discordgo.ApplicationCommandOptionRole &&
				data.Resolved != nil {
				roleID, ok := option.Value.(string)
				if ok {
					selected = data.Resolved.Roles[roleID]
				}
			}
		}

		switch {
		case selected == nil:
			reply = "Choose a valid role from this server."
		case selected.ID == guildID:
			reply = "Choose a specific member role instead of @everyone."
		case selected.Managed:
			reply = "Choose a member role that is not managed by a bot or integration."
		case artwork == nil:
			reply = "Appwrite is unavailable. Check the bot's Appwrite configuration."
		default:
			err := store.save(
				context.Background(), artwork, guildID, selected.ID,
			)
			if err != nil {
				log.Printf("Could not save battle access: %v", err)
				reply = "Deep State couldn't save battle access. Check the bot logs."
			} else {
				reply = fmt.Sprintf(
					"Battle access is now available to <@&%s> and administrators.\nReports remain private to the person requesting them.",
					selected.ID,
				)
			}
		}
	}

	if _, err := session.InteractionResponseEdit(
		event.Interaction,
		&discordgo.WebhookEdit{
			Content:         &reply,
			AllowedMentions: &discordgo.MessageAllowedMentions{},
		},
	); err != nil {
		log.Printf("Could not respond to battle access command: %v", err)
	}
}
