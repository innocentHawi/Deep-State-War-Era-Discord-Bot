package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/bwmarrin/discordgo"
)

// mediaCommandGroup defines /deepstate media list, add, and remove for managing welcome artwork.
func mediaCommandGroup() *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{
		Type:        discordgo.ApplicationCommandOptionSubCommandGroup,
		Name:        "media",
		Description: "Manage welcome artwork",
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "list",
				Description: "List welcome artwork and file IDs",
			},
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "add",
				Description: "Upload a PNG or GIF to the welcome rotation",
				Options: []*discordgo.ApplicationCommandOption{
					// Discord supplies the uploaded file's metadata with the interaction.
					{
						Type:        discordgo.ApplicationCommandOptionAttachment,
						Name:        "file",
						Description: "PNG or GIF up to 5 MiB",
						Required:    true,
					},
				},
			},
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "remove",
				Description: "Remove welcome artwork by file ID",
				Options: []*discordgo.ApplicationCommandOption{
					// Identify the artwork using its ID from the media list command.
					{
						Type:        discordgo.ApplicationCommandOptionString,
						Name:        "file_id",
						Description: "Copy the file ID from /deepstate media list",
						Required:    true,
						MaxLength:   36,
					},
				},
			},
		},
	}
}

// onMediaCommand handles welcome artwork commands for administrators only.
func onMediaCommand(
	session *discordgo.Session,
	event *discordgo.InteractionCreate,
	guildID string,
	artwork *appwriteArtwork,
	rotation *welcomeRotation,
) {
	// Handle only application commands from the configured server.
	if event.GuildID != guildID || event.Type != discordgo.InteractionApplicationCommand {
		return
	}

	// Verify the /deepstate media path and supported action before responding.
	data := event.ApplicationCommandData()
	if data.Name != "deepstate" || len(data.Options) != 1 {
		return
	}
	group := data.Options[0]
	if group.Name != "media" || len(group.Options) != 1 {
		return
	}

	action := group.Options[0]
	if action.Name != "list" && action.Name != "add" && action.Name != "remove" {
		return
	}

	// Keep permission errors, storage errors, and command results private to the caller.
	response := &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral},
	}

	switch {
	// Reject missing member details and members without Administrator permission.
	case event.Member == nil || event.Member.Permissions&discordgo.PermissionAdministrator == 0:
		response.Data.Content = "You need Administrator permission to manage welcome artwork."
	case artwork == nil:
		response.Data.Content = "Appwrite artwork storage is unavailable. Check the bot configuration."
	case action.Name == "list":
		// Listing artwork does not consume a write attempt or trigger the cooldown.
		response.Type = discordgo.InteractionResponseDeferredChannelMessageWithSource
	case event.Member.User == nil || event.Member.User.ID == "":
		response.Data.Content = "Deep State couldn't identify the administrator who ran this command."
	case !artwork.startMediaWrite(event.Member.User.ID):
		// Add and remove share the same per-user cooldown.
		response.Data.Content = "Wait 10 seconds between attempts to add or remove welcome artwork."
	default:
		// Acknowledge immediately while Appwrite is queried, then fill in the reply later.
		response.Type = discordgo.InteractionResponseDeferredChannelMessageWithSource
	}

	// Stop if the acknowledgement fails instead of trying to edit a nonexistent reply.
	if err := session.InteractionRespond(event.Interaction, response); err != nil {
		log.Printf("Could not acknowledge media list: %v", err)
		return
	}
	// Only dispatch work when the interaction was deferred, not rejected.
	if response.Type != discordgo.InteractionResponseDeferredChannelMessageWithSource {
		return
	}

	var content string
	switch action.Name {
	case "list":
		// The list helper edits the reply itself, so skip the shared reply below.
		sendArtworkList(session, event.Interaction, artwork)
		return
	case "add":
		// Resolve the attachment option's ID to the file metadata supplied by Discord.
		var attachment *discordgo.MessageAttachment
		if option := action.GetOption("file"); option != nil && data.Resolved != nil {
			id, _ := option.Value.(string)
			attachment = data.Resolved.Attachments[id]
		}

		content = addArtwork(context.Background(), artwork, rotation, guildID, event.ID, attachment)
	case "remove":
		// Read the selected file ID and pass it to the removal helper.
		var id string
		if option := action.GetOption("file_id"); option != nil {
			id, _ = option.Value.(string)
		}
		content = removeArtwork(context.Background(), artwork, rotation, guildID, id)
	}

	// Replace the original private acknowledgement with the add or remove result.
	if _, err := session.InteractionResponseEdit(event.Interaction, &discordgo.WebhookEdit{
		Content: &content,
	}); err != nil {
		log.Printf("Could not reply to media %s: %v", action.Name, err)
	}
}

// sendArtworkList replaces the deferred reply with artwork IDs and filenames, or an error.
func sendArtworkList(session *discordgo.Session, interaction *discordgo.Interaction, artwork *appwriteArtwork) {
	// Reuse the shared PNG/GIF filter and ten-second listing timeout.
	files, err := artwork.listWelcomeFiles(context.Background())
	var content string
	// Disable mentions so artwork filenames cannot cause unwanted pings.
	edit := &discordgo.WebhookEdit{
		Content:         &content,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}

	switch {
	case err != nil:
		log.Printf("Could not list Appwrite artwork for Discord: %v", err)
		content = "Deep State couldn't reach the artwork bucket. Try again shortly."
	case len(files) == 0:
		content = "There are no PNG or GIF files in the welcome artwork bucket."
	default:
		// Build one row per file, quoting filenames to make unusual characters visible.
		var rows strings.Builder
		for _, file := range files {
			fmt.Fprintf(&rows, "%s  %q\n", file.ID, file.Name)
		}

		title := fmt.Sprintf("**Welcome artwork (%d)**", len(files))
		body := rows.String()
		// Escape backticks so filenames cannot break out of the Discord code block.
		safeBody := strings.ReplaceAll(body, "`", `\x60`)
		content = title + "\n```\n" + safeBody + "```"

		// Attach the full list as a text file when the inline reply exceeds 2,000 bytes.
		if len(content) > 2000 {
			content = title + "\nThe full list is attached."
			edit.Files = []*discordgo.File{
				{Name: "welcome-artwork.txt", Reader: strings.NewReader(body)},
			}
		}
	}

	// Edit the original private acknowledgement rather than sending a new channel message.
	if _, err := session.InteractionResponseEdit(interaction, edit); err != nil {
		log.Printf("Could not send media list: %v", err)
	}
}

// addArtwork validates a Discord attachment, uploads it, and refreshes the rotation.
// Its returned message is used in the command's private reply.
func addArtwork(
	ctx context.Context,
	artwork *appwriteArtwork,
	rotation *welcomeRotation,
	guildID string,
	id string,
	file *discordgo.MessageAttachment,
) string {
	// Reject missing attachments, oversized metadata, and unsafe filename characters early.
	if file == nil {
		return "Attach a PNG or GIF in the `file` field."
	}
	if file.Size > maxArtworkBytes {
		return "The artwork must be 5 MiB or smaller."
	}
	if strings.ContainsAny(file.Filename, "/\\\r\n\x00") {
		return "Rename the file and try again."
	}

	data, err := downloadDiscordAttachment(ctx, artwork.client, file.URL)
	if err != nil {
		return err.Error()
	}

	// Require the filename extension to match the PNG/GIF type detected from the bytes.
	ext := strings.ToLower(path.Ext(file.Filename))
	kind := http.DetectContentType(data)
	if (ext != ".png" || kind != "image/png") && (ext != ".gif" || kind != "image/gif") {
		return "Choose a PNG or GIF with the matching `.png` or `.gif` extension."
	}

	// Reserve a daily server slot only after the attachment passes validation.
	slot, refusal := artwork.reserveMediaSlot(ctx, guildID, "add")
	if refusal != "" {
		return refusal
	}

	// Use the interaction ID to let staff check an uncertain upload before retrying.
	if err := artwork.createFile(ctx, id, file.Filename, data); err != nil {
		// Release confirmed rejections; uncertain failures keep their slot reserved.
		artwork.releaseUnusedMediaSlot(ctx, slot, err)
		log.Printf("Could not confirm artwork upload %s: %v", id, err)
		return fmt.Sprintf("Appwrite didn't confirm the upload. Check `/deepstate media list` for ID `%s` before retrying.", id)
	}
	// Refresh immediately after upload; a failed refresh can be retried by the watcher.
	if err := artwork.refreshRotation(ctx, rotation); err != nil {
		return fmt.Sprintf("Uploaded file `%s`. The rotation will refresh again on the next scheduled check.", id)
	}
	return fmt.Sprintf("Added artwork to the welcome rotation. File ID `%s`.", id)
}

// removeArtwork checks the welcome file list, deletes the matching file, and refreshes the rotation.
// Its returned message is used in the command's private reply.
func removeArtwork(
	ctx context.Context,
	artwork *appwriteArtwork,
	rotation *welcomeRotation,
	guildID string,
	id string,
) string {
	// Ignore surrounding whitespace when staff paste a file ID.
	id = strings.TrimSpace(id)

	// Look up the ID in the same filtered PNG/GIF list shown by the list command.
	files, err := artwork.listWelcomeFiles(ctx)
	if err != nil {
		log.Printf("Could not check artwork before removal: %v", err)
		return "Couldn't check the welcome artwork list. Try again shortly."
	}
	if !slices.ContainsFunc(files, func(file appwriteFile) bool {
		return file.ID == id
	}) {
		return "No welcome artwork matches that ID. Copy an ID from `/deepstate media list`."
	}

	// Reserve a daily server slot only after confirming the ID is in the welcome list.
	slot, refusal := artwork.reserveMediaSlot(ctx, guildID, "remove")
	if refusal != "" {
		return refusal
	}

	// Ask Appwrite to delete the file; an uncertain result should be checked before retrying.
	deleted, err := artwork.deleteFile(ctx, id)
	if err != nil {
		// Release confirmed rejections; uncertain failures keep their slot reserved.
		artwork.releaseUnusedMediaSlot(ctx, slot, err)
		log.Printf("Could not confirm artwork removal %s: %v", id, err)
		return "Appwrite didn't confirm the removal. Check `/deepstate media list` before retrying."
	}
	if !deleted {
		// An already-missing file made no change, so its slot can be used again.
		artwork.releaseUnusedMediaSlot(ctx, slot, nil)
	}

	// The file may have disappeared between the lookup and the delete request.
	reply := fmt.Sprintf("Removed artwork `%s` from the storage.", id)
	if !deleted {
		reply = fmt.Sprintf("Artwork `%s` was already gone from the storage.", id)
	}
	// Refresh immediately so the rotation reflects the removal; the watcher retries on failure.
	if err := artwork.refreshRotation(ctx, rotation); err != nil {
		return reply + " The bot will retry refreshing the rotation on the next scheduled check."
	}
	return reply + " The welcome rotation has been refreshed."
}

// downloadDiscordAttachment downloads a directly uploaded Discord attachment without Appwrite headers.
func downloadDiscordAttachment(ctx context.Context, client *http.Client, rawURL string) ([]byte, error) {
	// Accept only HTTPS attachment URLs on the two supported Discord hosts.
	attachmentURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("couldn't read the Discord attachment URL")
	}

	validHost := attachmentURL.Host == "cdn.discordapp.com" ||
		attachmentURL.Host == "media.discordapp.net"

	// Allow both regular attachments and attachments from private interactions.
	validPath := strings.HasPrefix(attachmentURL.Path, "/attachments/") ||
		strings.HasPrefix(attachmentURL.Path, "/ephemeral-attachments/")

	if attachmentURL.Scheme != "https" || attachmentURL.User != nil ||
		!validHost || !validPath {
		return nil, fmt.Errorf("Discord returned an unsupported attachment URL")
	}

	// Keep the original URL, including its signed query parameters, for the request.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("couldn't open the Discord attachment")
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't download the Discord attachment")
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Discord returned HTTP %d for the attachment", res.StatusCode)
	}
	// Read one byte beyond the limit to detect oversized data regardless of file metadata.
	data, err := io.ReadAll(io.LimitReader(res.Body, maxArtworkBytes+1))
	if err != nil {
		return nil, fmt.Errorf("couldn't finish downloading the Discord attachment")
	}
	if len(data) > maxArtworkBytes {
		return nil, fmt.Errorf("the artwork must be 5 MiB or smaller")
	}
	return data, nil
}
