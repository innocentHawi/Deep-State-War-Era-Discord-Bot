package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

func main() {
	token := os.Getenv("DISCORD_BOT_TOKEN") //token and token check
	if token == "" {
		log.Fatal("Set DISCORD_BOT_TOKEN before starting the bot")
	}

	// Select the server used for member events, saved wording, and command registration.
	guildID := os.Getenv("DISCORD_SERVER_ID")
	if guildID == "" {
		log.Fatal("Set DISCORD_SERVER_ID to your test server ID")
	}

	// Configure the optional War Era client; battle commands make requests when invoked.
	warEra := warEraClientFromEnv()

	// Load saved wording from this server's JSON file, using defaults if it does not exist.
	textStore, err := loadMessageText("messages-" + guildID + ".json")
	if err != nil {
		log.Fatalf("Could not load message text: %v", err)
	}

	//read the lobby channel ID
	lobbyChannelID := os.Getenv("DISCORD_LOBBY_CHANNEL_ID")
	if lobbyChannelID == "" {
		log.Fatal("Set DISCORD_LOBBY_CHANNEL_ID to your test lobby channel ID")
	}

	session, err := discordgo.New("Bot " + token) //prepare session
	if err != nil {
		log.Fatalf("Could not create Discord session: %v", err)
	}

	session.Identify.Intents = discordgo.IntentsGuilds | discordgo.IntentsGuildMembers //we combine the two event subscriptions
	//discordgo.IntentsGuilds - allows  bot to know when it joins/leaves a server, when channels are created or deleted, and when roles are updated.
	//discordgo.IntentsGuildMembers -  requests events related to server members.
	// Enable the privileged Server Members Intent in the Discord Developer Portal too.
	session.AddHandler(onReady) //pass the onReady function to the session

	// Start with an empty pool for the sender's bundled-banner fallback.
	rotation := &welcomeRotation{}
	// Check the optional Appwrite configuration once at startup.
	remoteArtwork, err := appwriteArtworkFromEnv()

	if err != nil {
		log.Printf("Could not configure Appwrite artwork, using bundled banner: %v", err)
	} else if remoteArtwork != nil {
		// Cancel background refreshes when main returns.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		// Load the initial file IDs, then watch for changes in the background.
		remoteArtwork.refreshRotation(ctx, rotation)
		go remoteArtwork.watchRotation(ctx, rotation)
	}

	// Load reception settings once at startup when Appwrite is configured.
	if remoteArtwork != nil {
		settings, err := remoteArtwork.loadReceptionSettings(context.Background(), guildID)
		if err != nil {
			// Log unavailable settings while allowing the rest of startup to continue.
			log.Printf("Reception settings unavailable: %v", err)
		} else {
			log.Printf(
				"Loaded reception settings: channel=%s category=%s staff_roles=%d",
				settings.ReceptionChannelID,
				settings.TicketCategoryID,
				len(settings.StaffRoleIDs),
			)
		}
	}

	// Read verification settings once at startup and trim surrounding whitespace.
	verificationPanelURL := strings.TrimSpace(os.Getenv("DISCORD_VERIFICATION_PANEL_URL"))
	verificationPrompt := strings.TrimSpace(os.Getenv("DISCORD_VERIFICATION_PROMPT"))
	// Use the Reception instructions when no custom prompt is provided.
	if verificationPrompt == "" {
		verificationPrompt = "Your first stop is **Reception**. Open a verification ticket and our staff will help you get set up."
	}

	//registers an event handler that triggers automatically whenever a new user joins the Discord server (guild)
	session.AddHandler(func(s *discordgo.Session, event *discordgo.GuildMemberAdd) {
		// Read the latest saved welcome wording for each join.
		onMemberJoin(s, event, guildID, lobbyChannelID, rotation, textStore.snapshot().Welcome, verificationPanelURL, verificationPrompt, remoteArtwork)
	})

	// Load this server's saved join roles once at startup when Appwrite is configured.
	// Keep the snapshot unavailable until settings load successfully.
	joinRoles := &joinRoleStore{}
	if remoteArtwork != nil {
		savedRoleIDs, err := remoteArtwork.loadJoinRoleIDs(context.Background(), guildID)
		if err != nil {
			log.Printf("Could not load join roles from Appwrite: %v", err)
		} else {
			joinRoles.current.Store(&joinRoleSnapshot{ids: savedRoleIDs})
			log.Printf("Loaded %d join roles from Appwrite", len(savedRoleIDs))
		}
	}
	// Load this server's battle access setting once at startup.
	// Publish a snapshot only when Appwrite confirms the lookup succeeded.
	battleAccess := &battleAccessStore{}

	if remoteArtwork != nil {
		roleID, err := remoteArtwork.loadBattleAccessRole(
			context.Background(), guildID,
		)
		if err != nil {
			log.Printf("Could not load battle access from Appwrite: %v", err)
		} else {
			battleAccess.current.Store(&battleAccessSnapshot{roleID: roleID})
			log.Printf("Loaded battle access settings from Appwrite")
		}
	}

	// Register role assignment separately from the welcome message handler.
	session.AddHandler(func(s *discordgo.Session, event *discordgo.GuildMemberAdd) {
		// Read the latest complete list, including any roles saved after startup.
		roleIDs, _ := joinRoles.snapshot()
		onJoinRoles(s, event, guildID, roleIDs)
	})

	//register the departure handler
	departureChannelID := os.Getenv("DISCORD_DEPARTURE_CHANNEL_ID")
	// Departure messages are enabled only when a destination channel is configured.
	if departureChannelID != "" {
		// Use departure.gif unless an optional environment variable overrides its path.
		gifPath := os.Getenv("DISCORD_DEPARTURE_GIF_PATH")
		if gifPath == "" {
			gifPath = "departure.gif"
		}

		// Load the GIF once at startup; a read failure allows text-only departures.
		departureGIF, err := os.ReadFile(gifPath)
		if err != nil {
			log.Printf("Could not read departure GIF %q: %v", gifPath, err)
			departureGIF = nil
		}

		session.AddHandler(func(s *discordgo.Session, event *discordgo.GuildMemberRemove) {
			// Read the latest saved departure wording for each departure.
			onMemberLeave(s, event, guildID, departureChannelID, departureGIF, textStore.snapshot().Departure)
		})
	}

	// Reuse the existing report subcommand and its battle-link input.
	battleGroup := battleCommandGroup()
	// Zero default permissions restrict the command to administrators unless overridden in Discord.
	adminOnly := int64(0)

	battleReportCommand := &discordgo.ApplicationCommand{
		Name:                     "battle",
		Description:              "View War Era battle reports",
		DefaultMemberPermissions: &adminOnly,
		Options:                  battleGroup.Options,
	}

	// /deepstate battle now contains only the admin settings command.
	battleGroup.Options = []*discordgo.ApplicationCommandOption{
		battleAccessCommand(),
	}

	// Build the command before registering handlers so help can browse the same definition.
	command := deepStateTextCommand()
	command.Options = append(command.Options,
		mediaCommandGroup(),
		roleCommandGroup(),
		// Let administrators manage the feed's saved country list.
		feedCommandGroup(),
		// Register administrator commands for the server's saved military units.
		unitSettingsCommandGroup(),
		// Register the administrator command for publishing the reception panel.
		receptionCommandGroup(),
		// Register administrator commands for existing embassy channel mappings.
		embassyCommandGroup(),
		// Register the command for staff-approved citizen admission.
		citizenCommandGroup(),
		// Keep battle access settings under /deepstate.
		battleGroup,
		&discordgo.ApplicationCommandOption{
			Type:        discordgo.ApplicationCommandOptionSubCommand,
			Name:        "help",
			Description: "Browse Deep State commands by category",
		},
	)

	// Configure readiness access using the officer role, channel, and existing API connections.
	readiness := &unitReadiness{
		guildID:       guildID,
		officerRoleID: strings.TrimSpace(os.Getenv("DISCORD_UNIT_OFFICER_ROLE_ID")),
		channelID:     strings.TrimSpace(os.Getenv("DISCORD_UNIT_CHANNEL_ID")),
		api:           warEra,
		store:         remoteArtwork,
	}

	// Share one reception service across panel commands and ticket-button interactions.
	reception := &receptionService{
		guildID: guildID,
		store:   remoteArtwork,
		api:     warEra, // Share the configured War Era client with reception.
	}

	// Register command handlers, including the interactive help browser.
	session.AddHandler(func(s *discordgo.Session, event *discordgo.InteractionCreate) {
		// Each handler checks the command path and ignores commands it does not handle.
		onTextEdit(s, event, guildID, textStore)
		onMediaCommand(s, event, guildID, remoteArtwork, rotation)
		onRoleCommand(s, event, guildID, joinRoles, remoteArtwork)
		onFeedCommand(s, event, guildID, warEra, remoteArtwork)
		onUnitSettingsCommand(s, event, guildID, warEra, remoteArtwork)
		// Route reception commands and button clicks through the shared service.
		reception.handle(s, event)
		// Route readiness requests and registered-unit autocomplete through the same instance.
		readiness.handle(s, event)
		// Route access settings and reports separately; each handler checks its own subcommand.
		onBattleAccessCommand(s, event, guildID, remoteArtwork, battleAccess)
		onBattleCommand(s, event, guildID, warEra, battleAccess)
		onDeepStateHelp(s, event, guildID, command, battleAccess)
	})

	//connect to Discord session
	if err := session.Open(); err != nil {
		log.Fatalf("Could not connect to Discord: %v", err)
	}
	//close the session when main returns
	defer func() {
		if err := session.Close(); err != nil {
			log.Printf("Could not close Discord session: %v", err)
		}
	}()

	// Validate and log the Benin embassy template after connecting, without creating a channel.
	if remoteArtwork != nil {
		// Share a fifteen-second deadline across settings loading and Discord resource checks.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		settings, err := remoteArtwork.loadReceptionSettings(ctx, guildID)
		if err != nil {
			log.Printf("Could not load embassy template settings: %v", err)
		} else if settings.EmbassyEnabled {
			template, err := reception.embassyTemplate(ctx, session, settings, warEraCountry{
				Name: "Benin",
				Code: "bj",
			})
			if err != nil {
				log.Printf("Embassy template validation failed: %v", err)
			} else {
				log.Printf(
					"Embassy template ready: name=%s category=%s",
					template.Name, template.ParentID,
				)
			}
		}
		// Release the preview context's timer once the check finishes.
		cancel()
	}

	// Enable the feed only when a destination channel and both API connections are configured.
	if feedChannelID := os.Getenv("DISCORD_FEED_CHANNEL_ID"); feedChannelID != "" {
		if warEra == nil || remoteArtwork == nil {
			log.Print("War Era feed requires WARERA_API_KEY and Appwrite")
		} else {
			// Run polling in the background with a context that shutdown can cancel.
			feedCtx, stopFeed := context.WithCancel(context.Background())
			feedDone := make(chan struct{})
			go func() {
				defer close(feedDone)
				runWarEraFeed(feedCtx, session, warEra, remoteArtwork, guildID, feedChannelID)
			}()
			// Cancel and wait for the feed before the earlier defer closes Discord.
			defer func() {
				stopFeed()
				<-feedDone
			}()
		}
	}

	// Register /deepstate in the configured server after connecting to Discord.
	// A registration failure is logged while the bot continues running.
	if _, err := session.ApplicationCommandCreate(
		session.State.User.ID, guildID, command,
	); err != nil {
		log.Printf("Could not register /deepstate: %v", err)
	}

	// Register the separate battle report command in the same configured guild.
	if _, err := session.ApplicationCommandCreate(
		session.State.User.ID, guildID, battleReportCommand,
	); err != nil {
		log.Printf("Could not register /battle: %v", err)
	}

	// Register /unit only when its officer role, channel, and API connections are configured.
	if readiness.configured() {
		if _, err := session.ApplicationCommandCreate(
			session.State.User.ID, guildID, unitReadinessCommand(),
		); err != nil {
			log.Printf("Could not register /unit: %v", err)
		}
	}

	// Buffer the interrupt signal so Ctrl+C can trigger session cleanup on return.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop) // Stop forwarding signals when main returns.

	log.Println("Deep State is running. Press Ctrl+C to stop.")
	// Keep the bot running until Ctrl+C sends an interrupt.
	<-stop
}

// handler receives the session as its first argument but only uses the event
func onReady(_ *discordgo.Session, event *discordgo.Ready) {
	fmt.Printf("Connected as %s\n", event.User.Username)
}

func onInteraction(session *discordgo.Session, event *discordgo.InteractionCreate) {
	//checks what kind of interaction arrived
	if event.Type != discordgo.InteractionApplicationCommand {
		return
	}

	commandName := event.ApplicationCommandData().Name

	var reply string
	switch commandName {
	case "enlist":
		reply = "Welcome to the **Republic of Kenya - WarEra!**"
	case "briefing":
		data, err := os.ReadFile("briefing.txt")
		if err != nil {
			log.Printf("Could not read briefing.txt: %v", err)
			reply = "The briefing is temporarily unavailable."
			break
		}

		reply = strings.TrimSpace(string(data))
		if reply == "" {
			reply = "No briefing has been posted yet."
		}
	default:
		return
	}

	//replies to that specific interaction
	err := session.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: reply,
			Flags:   discordgo.MessageFlagsEphemeral, //nly the person who ran the command can see the reply.
		},
	})
	if err != nil {
		log.Printf("Could not respond to /%s: %v", commandName, err)
	}
}

// even -> member join
func onMemberJoin(
	session *discordgo.Session,
	event *discordgo.GuildMemberAdd,
	guildID string,
	lobbyChannelID string,
	rotation *welcomeRotation,
	text messageText,
	verificationPanelURL string,
	verificationPrompt string,
	remoteArtwork *appwriteArtwork,
) {
	//limits welcomes to the configured server and skips bot accounts
	if event.GuildID != guildID || event.User.Bot {
		return
	}

	message := strings.ReplaceAll(text.Text, "{mention}", event.User.Mention())

	//count server members using the functions countServerMembers and ordinal
	count, err := countServerMembers(session, guildID)
	if err != nil {
		log.Printf("Could not count server members: %v", err)
	} else if count > 0 {
		message += "\n" + strings.ReplaceAll(text.CountText, "{ordinal}", ordinal(count))
	}

	//sending content and file
	welcome := &discordgo.MessageSend{
		Content:         message,
		AllowedMentions: &discordgo.MessageAllowedMentions{Users: []string{event.User.ID}},
	}

	// Read the next remote or local artwork into memory, falling back to the bundled banner.
	mediaPath, media, err := readWelcomeMedia(rotation.next(), remoteArtwork)

	if err != nil {
		log.Printf("Could not read %s: %v", mediaPath, err)
	} else if strings.EqualFold(filepath.Ext(mediaPath), ".gif") {
		footerText := event.Member.DisplayName()
		if count > 0 {
			footerText += fmt.Sprintf(" · Member #%d", count)
		}

		welcome.Files = []*discordgo.File{
			{
				Name:        "welcome.gif",
				ContentType: "image/gif",
				Reader:      bytes.NewReader(media),
			},
		}
		welcome.Embeds = []*discordgo.MessageEmbed{
			{
				Image: &discordgo.MessageEmbedImage{
					URL: "attachment://welcome.gif",
				},
				Footer: &discordgo.MessageEmbedFooter{
					Text:    footerText,
					IconURL: event.Member.AvatarURL("64"),
				},
			},
		}
	} else {
		card, err := renderWelcomeCard(media, event.Member, count)
		if err != nil {
			log.Printf("Could not render welcome card: %v", err)
			card = media
		}

		welcome.Files = []*discordgo.File{
			{
				Name:        "welcome.png",
				ContentType: "image/png",
				Reader:      bytes.NewReader(card),
			},
		}
	}

	// Add verification instructions only when a panel URL is configured.
	// The link button opens the URL directly without an interaction handler.
	if verificationPanelURL != "" {
		welcome.Content += "\n\n" + verificationPrompt
		welcome.Components = []discordgo.MessageComponent{
			discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.Button{
						Label: "🎟️ Get Verified",
						Style: discordgo.LinkButton,
						URL:   verificationPanelURL,
					},
				},
			},
		}
	}

	//ChannelMessageSendComplex sends both Content and Files together
	if _, err := session.ChannelMessageSendComplex(lobbyChannelID, welcome); err != nil {
		log.Printf("Could not send lobby welcome: %v", err)
	}
}

// readWelcomeMedia downloads the selected Appwrite artwork or reads the bundled banner.
// Returned bytes stay in memory; the returned name tells the renderer the image type.
func readWelcomeMedia(selected string, remoteArtwork *appwriteArtwork) (string, []byte, error) {
	const fallback = "welcome.png"

	if selected != "" && remoteArtwork != nil {
		// Use the detected extension without saving the downloaded artwork to disk.
		data, extension, err := remoteArtwork.downloadFile(context.Background(), selected)
		if err == nil {
			log.Printf("Downloaded Appwrite welcome artwork %s (%s)", selected, extension)
			return "welcome" + extension, data, nil
		}
		log.Printf("Could not download Appwrite artwork %q, using bundled banner: %v", selected, err)
	}

	// Missing Appwrite, an empty selection, or a failed download uses the bundled banner.
	data, err := os.ReadFile(fallback)
	return fallback, data, err
}

// event -> member leaves
func onMemberLeave(
	session *discordgo.Session,
	event *discordgo.GuildMemberRemove,
	guildID string,
	departureChannelID string,
	departureGIF []byte,
	text messageText,
) {
	//limits welcomes to the configured server and skips bot accounts
	if event.GuildID != guildID || event.User.Bot {
		return
	}

	message := strings.ReplaceAll(text.Text, "{name}", event.User.DisplayName())

	count, err := countServerMembers(session, guildID)
	if err != nil {
		log.Printf("Could not count members after departure: %v", err)
	} else {
		message += "\n" + strings.ReplaceAll(text.CountText, "{count}", fmt.Sprint(count))
	}

	departure := &discordgo.MessageSend{
		Content:         message,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}

	if len(departureGIF) > 0 {
		departure.Files = []*discordgo.File{
			{
				Name:        "departure.gif",
				ContentType: "image/gif",
				Reader:      bytes.NewReader(departureGIF),
			},
		}
	}

	if _, err := session.ChannelMessageSendComplex(departureChannelID, departure); err != nil {
		log.Printf("Could not send departure message: %v", err)
	}
}

// function to count server members
func countServerMembers(session *discordgo.Session, guildID string) (int, error) {
	const pageSize = 1000
	count := 0
	after := ""

	for {
		members, err := session.GuildMembers(guildID, after, pageSize)
		if err != nil {
			return 0, err
		}

		count += len(members)
		if len(members) < pageSize {
			return count, nil
		}

		after = members[len(members)-1].User.ID
	}
}

func ordinal(n int) string {
	suffix := "th"

	lastTwoDigits := n % 100
	if lastTwoDigits < 11 || lastTwoDigits > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}

	return fmt.Sprintf("%d%s", n, suffix)
}
