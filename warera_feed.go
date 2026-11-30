package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Poll for new events every twenty minutes after the initial startup poll.
const warEraFeedInterval = 20 * time.Minute

// feedRowID produces a stable 32-character row ID from the record kind, server, and source ID.
// Different kinds keep country checkpoints separate from event delivery records.
func feedRowID(kind, guildID, id string) string {
	sum := sha256.Sum256([]byte(kind + ":" + guildID + ":" + id))
	return hex.EncodeToString(sum[:16])
}

// feedState reads a checkpoint or delivery value. Only a missing row returns an empty value.
func (a *appwriteArtwork) feedState(
	ctx context.Context, rowID string,
) (string, error) {
	res, err := a.feedStateRequest(ctx, http.MethodGet, rowID, nil)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()

	// Limit settings and error decoding to 64 KiB.
	decoder := json.NewDecoder(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode == http.StatusOK {
		var row struct {
			Value string `json:"value"`
		}
		if err := decoder.Decode(&row); err != nil {
			return "", err
		}
		if row.Value == "" {
			return "", fmt.Errorf("feed state row %s has an empty value", rowID)
		}
		return row.Value, nil
	}

	// A missing table or another 404 is an error, not an uninitialized feed record.
	if res.StatusCode == http.StatusNotFound {
		var detail struct {
			Type string `json:"type"`
		}
		if err := decoder.Decode(&detail); err == nil && detail.Type == "row_not_found" {
			return "", nil
		}
	}
	return "", fmt.Errorf("Appwrite feed read returned HTTP %d", res.StatusCode)
}

// saveFeedState creates or updates a row's value with a checkpoint or Discord message ID.
func (a *appwriteArtwork) saveFeedState(
	ctx context.Context, rowID, value string,
) error {
	body, err := json.Marshal(map[string]map[string]string{
		"data": {"value": value},
	})
	if err != nil {
		return err
	}

	res, err := a.feedStateRequest(ctx, http.MethodPut, rowID, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return fmt.Errorf("Appwrite feed save returned HTTP %d", res.StatusCode)
	}
	return nil
}

// feedStateRequest shares Appwrite authentication and the caller's context across feed requests.
// The caller owns the returned response and must close its body.
func (a *appwriteArtwork) feedStateRequest(
	ctx context.Context, method, rowID string, body []byte,
) (*http.Response, error) {
	req, err := http.NewRequestWithContext(
		ctx, method, a.feedStateRowsURL+"/"+rowID, bytes.NewReader(body),
	)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return a.client.Do(req)
}

// runWarEraFeed polls Kenya's events until canceled. Run one feed-enabled instance per server.
// Saved delivery records prevent normal retries from reposting already recorded events.
func runWarEraFeed(
	ctx context.Context,
	session *discordgo.Session,
	api *warEraClient,
	store *appwriteArtwork,
	guildID, channelID string,
) {
	const kenyaID = "6813b6d546e731854c7ac86e"

	ticker := time.NewTicker(warEraFeedInterval)
	defer ticker.Stop()

	// Load the country directory when the first post needs it.
	var countryNames map[string]string

	poll := func(ctx context.Context) error {
		// Each server and country has its own saved position in the event stream.
		checkpointRow := feedRowID("checkpoint", guildID, kenyaID)
		checkpoint, err := store.feedState(ctx, checkpointRow)
		if err != nil {
			return err
		}

		events, next, err := api.getNewCountryEvents(ctx, kenyaID, checkpoint)
		if err != nil {
			return err
		}
		if next == "" || next == checkpoint {
			return nil
		}

		for _, event := range events {
			// Key delivery by server and event, allowing future country feeds to share deduplication.
			deliveryRow := feedRowID("delivery", guildID, event.ID)
			delivered, err := store.feedState(ctx, deliveryRow)
			if err != nil {
				return err
			}
			if delivered != "" {
				continue
			}

			// Cache country names for this feed run instead of fetching them for every post.
			if countryNames == nil {
				countries, err := api.getCountries(ctx)
				if err != nil {
					return err
				}
				countryNames = make(map[string]string, len(countries))
				for _, country := range countries {
					countryNames[country.ID] = country.Name
				}
			}

			// Disable mentions in event text and let the poll deadline cancel the Discord request.
			msg, err := session.ChannelMessageSendComplex(
				channelID,
				&discordgo.MessageSend{
					Content: formatWarEraEvent(event, countryNames, []string{"Kenya"}),
					AllowedMentions: &discordgo.MessageAllowedMentions{
						Parse: []discordgo.AllowedMentionType{},
					},
				},
				discordgo.WithContext(ctx),
			)
			if err != nil {
				return fmt.Errorf("post event %s: %w", event.ID, err)
			}
			// A stop or save failure after Discord accepts the post can still cause a duplicate on retry.
			if err := store.saveFeedState(ctx, deliveryRow, msg.ID); err != nil {
				return fmt.Errorf("record Discord message %s: %w", msg.ID, err)
			}
		}

		// Advance only after all deliveries are recorded. The first poll saves a baseline without posts.
		if err := store.saveFeedState(ctx, checkpointRow, next); err != nil {
			return err
		}
		if checkpoint == "" {
			log.Printf("War Era feed baseline saved for Kenya: %s", next)
		}
		return nil
	}

	for {
		// Poll immediately, then wait for the ticker. Each poll gets a three-minute deadline.
		pollCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		err := poll(pollCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("War Era feed poll failed: %v", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
