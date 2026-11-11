package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/bwmarrin/discordgo"
)

// messageText holds the main message and the separate member-count line.
type messageText struct {
	Text      string `json:"text"`
	CountText string `json:"count_text"`
}

type messageTextSettings struct {
	Welcome   messageText `json:"welcome"`
	Departure messageText `json:"departure"`
}

// messageTextStore protects shared settings while handlers read or update them.
type messageTextStore struct {
	mu       sync.RWMutex
	path     string
	settings messageTextSettings
}

func loadMessageText(path string) (*messageTextStore, error) {
	//Start with defaults so a missing file or omitted JSON fields retain usable wording.
	store := &messageTextStore{
		path: path,
		settings: messageTextSettings{
			Welcome: messageText{
				Text:      "Welcome {mention} to the **Republic of Kenya - WarEra**! 🇰🇪",
				CountText: "You're our **{ordinal} member**!",
			},
			Departure: messageText{
				Text:      "**{name} ameondoka kwa rada.**",
				CountText: "Rende imebaki watu **{count}**.",
			},
		},
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &store.settings); err != nil {
		return nil, err
	}
	return store, nil
}

// snapshot returns a copy of the settings under a read lock.
func (store *messageTextStore) snapshot() messageTextSettings {
	store.mu.RLock()
	defer store.mu.RUnlock()
	return store.settings
}

func (store *messageTextStore) save(kind string, text messageText) error {
	store.mu.Lock()
	defer store.mu.Unlock()

	updated := store.settings
	//Update a copy so failed saves leave the active settings unchanged.
	switch kind {
	case "welcome":
		updated.Welcome = text
	case "departure":
		updated.Departure = text
	default:
		return fmt.Errorf("unknown message type %q", kind)
	}

	// Write beside the destination, then rename to avoid exposing a partially written file.
	temp, err := os.CreateTemp(filepath.Dir(store.path), ".deep-state-text-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())

	writeErr := json.NewEncoder(temp).Encode(updated)
	closeErr := temp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(temp.Name(), store.path); err != nil {
		return err
	}

	//Publish the new settings only after the file has been replaced successfully.
	store.settings = updated
	return nil
}

// deepStateTextCommand defines /deepstate text help and edit with its required inputs.
func deepStateTextCommand() *discordgo.ApplicationCommand {
	// Limit command access by default to members with Manage Server permission.
	permissions := int64(discordgo.PermissionManageGuild)

	return &discordgo.ApplicationCommand{
		Name:                     "deepstate",
		Description:              "Configure Deep State",
		DefaultMemberPermissions: &permissions,
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommandGroup,
				Name:        "text",
				Description: "Configure message wording",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Type:        discordgo.ApplicationCommandOptionSubCommand,
						Name:        "help",
						Description: "Show placeholders and examples for welcome and departure messages",
					},
					{
						Type:        discordgo.ApplicationCommandOptionSubCommand,
						Name:        "edit",
						Description: "Edit a welcome or departure message",
						Options: []*discordgo.ApplicationCommandOption{
							{
								Type:        discordgo.ApplicationCommandOptionString,
								Name:        "message",
								Description: "Which message to edit",
								Required:    true,
								Choices: []*discordgo.ApplicationCommandOptionChoice{
									{Name: "Welcome", Value: "welcome"},
									{Name: "Departure", Value: "departure"},
								},
							},
							{
								Type:        discordgo.ApplicationCommandOptionString,
								Name:        "text",
								Description: "Welcome: {mention} gives @kelvin. Departure: {name} gives kelvin.",
								Required:    true,
								MaxLength:   300,
							},
							{
								Type:        discordgo.ApplicationCommandOptionString,
								Name:        "count",
								Description: "Welcome: {ordinal} gives 4th. Departure: {count} gives 3.",
								Required:    true,
								MaxLength:   300,
							},
						},
					},
				},
			},
		},
	}
}

// textEditHelp provides copyable templates and explains each supported placeholder.
const textEditHelp = "**Deep State message placeholders**\n\n" +
	"**Welcome**\n" +
	"`{mention}` tags the new member. `{ordinal}` gives a number like `4th`.\n" +
	"Text: `Welcome {mention} to the **Republic of Kenya - WarEra**! 🇰🇪`\n" +
	"Count: `You're our **{ordinal} member**!`\n\n" +
	"**Departure**\n" +
	"`{name}` gives the display name. `{count}` gives the remaining member total.\n" +
	"Text: `**{name} ameondoka kwa rada.**`\n" +
	"Count: `Rende imebaki watu **{count}**.`"

// Match brace-enclosed placeholders so unsupported or misplaced ones can be rejected.
var messagePlaceholder = regexp.MustCompile(`\{[^{}\r\n]*\}`)

// validateMessageText checks each field before any saved wording is changed.
func validateMessageText(kind string, text messageText) error {
	var textPlaceholder, countPlaceholder string

	switch kind {
	case "welcome":
		textPlaceholder, countPlaceholder = "{mention}", "{ordinal}"
	case "departure":
		textPlaceholder, countPlaceholder = "{name}", "{count}"
	default:
		return fmt.Errorf("choose Welcome or Departure")
	}

	fields := []struct {
		name    string
		value   string
		allowed string
	}{
		{"text", text.Text, textPlaceholder},
		{"count", text.CountText, countPlaceholder},
	}

	for _, field := range fields {
		if field.value == "" {
			return fmt.Errorf("the `%s` field needs text", field.name)
		}

		// Plain wording is allowed; any placeholder used must belong to this field.
		for _, placeholder := range messagePlaceholder.FindAllString(field.value, -1) {
			if placeholder != field.allowed {
				return fmt.Errorf(
					"`%s` doesn't work in the %s `%s` field. Use `%s` there. See `/deepstate text help` for examples",
					placeholder, kind, field.name, field.allowed,
				)
			}
		}
	}

	return nil
}

func onTextEdit(
	session *discordgo.Session,
	event *discordgo.InteractionCreate,
	guildID string,
	store *messageTextStore,
) {
	//Accept only application commands from the configured server.
	if event.GuildID != guildID || event.Type != discordgo.InteractionApplicationCommand {
		return
	}

	//Check the command hierarchy before handling help or reading the edit options.
	data := event.ApplicationCommandData()
	if data.Name != "deepstate" || len(data.Options) != 1 {
		return
	}
	group := data.Options[0]
	if group.Name != "text" || len(group.Options) != 1 {
		return
	}

	action := group.Options[0]
	if action.Name != "help" && action.Name != "edit" {
		return
	}

	//Check permissions again when handling the request, including Administrator access.
	reply := "You need Manage Server permission to configure Deep State."
	allowed := int64(discordgo.PermissionManageGuild | discordgo.PermissionAdministrator)
	if event.Member != nil && event.Member.Permissions&allowed != 0 {
		if action.Name == "help" {
			reply = textEditHelp
		} else {
			// Trim submitted values before validating both message fields.
			values := make(map[string]string)
			for _, option := range action.Options {
				values[option.Name] = strings.TrimSpace(option.StringValue())
			}

			kind := values["message"]
			text := messageText{Text: values["text"], CountText: values["count"]}

			// Return a correction without saving if a field uses the wrong placeholder.
			if err := validateMessageText(kind, text); err != nil {
				reply = err.Error()
			} else if err := store.save(kind, text); err != nil {
				log.Printf("Could not save message text: %v", err)
				reply = "Deep State couldn't save the change. Check the bot logs."
			} else {
				reply = "Saved the new " + kind + " message."
			}
		}
	}

	//Show help, confirmation, or errors only to the member who ran the command.
	if err := session.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: reply,
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	}); err != nil {
		log.Printf("Could not respond to text edit: %v", err)
	}
}
