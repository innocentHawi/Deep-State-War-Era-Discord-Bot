package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"

	"github.com/bwmarrin/discordgo"
)

func main() {
	token := os.Getenv("DISCORD_BOT_TOKEN") //token and token check
	if token == "" {
		log.Fatal("Set DISCORD_BOT_TOKEN before starting the bot")
	}

	guildID := os.Getenv("DISCORD_SERVER_ID")
	if guildID == "" {
		log.Fatal("Set DISCORD_SERVER_ID to your test server ID")
	}

	session, err := discordgo.New("Bot " + token) //prepare session
	if err != nil {
		log.Fatalf("Could not create Discord session: %v", err)
	}

	session.Identify.Intents = discordgo.IntentsGuilds
	session.AddHandler(onReady) //pass the onReady function to the session
	session.AddHandler(onInteraction)

	if err := session.Open(); err != nil { //connect to Discord session
		log.Fatalf("Could not connect to Discord: %v", err)
	}
	defer session.Close() //close the session when main returns

	commands := []*discordgo.ApplicationCommand{
		{
			Name:        "enlist",
			Description: "Welcome to the Republic of Kenya - WarEra!",
		},
		{
			Name:        "briefing",
			Description: "Read the latest Kenya briefing",
		},
	}

	//registers each one
	for _, command := range commands {
		_, err := session.ApplicationCommandCreate(session.State.User.ID, guildID, command)
		if err != nil {
			log.Printf("Could not register /%s: %v", command.Name, err)
			return
		}

		log.Printf("Registered /%s in the test server", command.Name)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop) //wait for Ctrl+C

	log.Println("Deep State is running. Press Ctrl+C to stop.")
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
