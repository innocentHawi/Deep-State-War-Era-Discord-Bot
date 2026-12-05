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
	"net/url"
	"slices"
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

// saveFeedState saves settings or checkpoints without adding a delivery expiry.
func (a *appwriteArtwork) saveFeedState(
	ctx context.Context, rowID, value string,
) error {
	return a.saveFeedRow(ctx, rowID, map[string]string{"value": value})
}

// saveFeedDelivery records the Discord post with an expiry seven days from now.
func (a *appwriteArtwork) saveFeedDelivery(
	ctx context.Context, rowID, messageID string,
) error {
	return a.saveFeedRow(ctx, rowID, map[string]string{
		"value":      messageID,
		"expires_at": time.Now().UTC().Add(7 * 24 * time.Hour).Format(time.RFC3339),
	})
}

// saveFeedRow shares the JSON encoding and Appwrite save request for feed records.
func (a *appwriteArtwork) saveFeedRow(
	ctx context.Context, rowID string, fields map[string]string,
) error {
	body, err := json.Marshal(map[string]map[string]string{"data": fields})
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

// pruneExpiredFeedDeliveries deletes up to one hundred expired records per call.
func (a *appwriteArtwork) pruneExpiredFeedDeliveries(
	ctx context.Context, now time.Time,
) (int, error) {
	// Request rows whose expiry has passed, with a bounded batch size.
	query := url.Values{}
	filter, err := json.Marshal(struct {
		Method    string   `json:"method"`
		Attribute string   `json:"attribute"`
		Values    []string `json:"values"`
	}{
		Method:    "lessThanEqual",
		Attribute: "expires_at",
		Values:    []string{now.UTC().Format(time.RFC3339)},
	})
	if err != nil {
		return 0, err
	}
	query.Add("queries[]", string(filter))
	query.Add("queries[]", `{"method":"limit","values":[100]}`)

	req, err := http.NewRequestWithContext(
		ctx, http.MethodGet, a.feedStateRowsURL+"?"+query.Encode(), nil,
	)
	if err != nil {
		return 0, err
	}
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)

	res, err := a.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("list expired feed rows: HTTP %d", res.StatusCode)
	}

	// Limit response decoding to 2 MiB and retain expiry presence for defensive checks.
	var page struct {
		Rows []struct {
			ID        string     `json:"$id"`
			ExpiresAt *time.Time `json:"expires_at"`
		} `json:"rows"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&page); err != nil {
		return 0, err
	}

	deleted := 0
	for _, row := range page.Rows {
		// Never delete rows without an ID or expiry, or those whose expiry is still in the future.
		if row.ID == "" || row.ExpiresAt == nil || row.ExpiresAt.After(now) {
			continue
		}
		res, err := a.feedStateRequest(ctx, http.MethodDelete, row.ID, nil)
		if err != nil {
			return deleted, err
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			return deleted, fmt.Errorf("delete expired feed row %s: HTTP %d", row.ID, res.StatusCode)
		}
		deleted++
	}
	return deleted, nil
}

// runWarEraFeed polls the saved tracked countries until canceled. Run one feed-enabled instance per server.
// Saved delivery records prevent normal retries from reposting already recorded events.
func runWarEraFeed(
	ctx context.Context,
	session *discordgo.Session,
	api *warEraClient,
	store *appwriteArtwork,
	guildID, channelID string,
) {
	ticker := time.NewTicker(warEraFeedInterval)
	defer ticker.Stop()

	// Load the country directory when the first post needs it.
	var countryNames map[string]string

	poll := func(ctx context.Context, countryID string, trackedIDs []string) error {
		// Each server and country has its own saved position in the event stream.
		checkpointRow := feedRowID("checkpoint", guildID, countryID)
		checkpoint, err := store.feedState(ctx, checkpointRow)
		if err != nil {
			return err
		}

		events, next, err := api.getNewCountryEvents(ctx, countryID, checkpoint)
		if err != nil {
			return err
		}
		if next == "" || next == checkpoint {
			return nil
		}

		for _, event := range events {
			// Key delivery by server and event so shared events are skipped for later countries.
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

			// Label the current country and any other tracked countries involved in this event.
			var trackedNames []string
			for _, id := range trackedIDs {
				if id == countryID || slices.Contains(event.Countries, id) {
					name := countryNames[id]
					if name == "" {
						name = id
					}
					trackedNames = append(trackedNames, name)
				}
			}

			// Disable mentions in event text and let the poll deadline cancel the Discord request.
			msg, err := session.ChannelMessageSendComplex(
				channelID,
				&discordgo.MessageSend{
					Content: formatWarEraEvent(event, countryNames, trackedNames),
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
			if err := store.saveFeedDelivery(ctx, deliveryRow, msg.ID); err != nil {
				return fmt.Errorf("record Discord message %s: %w", msg.ID, err)
			}
		}

		// Advance only after all deliveries are recorded. The first poll saves a baseline without posts.
		if err := store.saveFeedState(ctx, checkpointRow, next); err != nil {
			return err
		}
		if checkpoint == "" {
			log.Printf("War Era feed baseline saved for %s: %s", countryID, next)
		}
		return nil
	}

	// A zero timestamp makes cleanup eligible on the first polling cycle.
	var lastFeedCleanup time.Time
	for {
		// Reload settings each cycle so country changes take effect without restarting.
		// Removed countries retain their checkpoints and resume from them if added again.
		settingsCtx, cancelSettings := context.WithTimeout(ctx, 15*time.Second)
		trackedIDs, err := store.loadFeedCountries(settingsCtx, guildID)
		cancelSettings()

		if err != nil {
			if ctx.Err() == nil {
				log.Printf("Could not load tracked countries: %v", err)
			}
		} else {
			// Poll countries sequentially with separate deadlines and shared delivery records.
			for _, countryID := range trackedIDs {
				if ctx.Err() != nil {
					return
				}
				pollCtx, cancelPoll := context.WithTimeout(ctx, 3*time.Minute)
				err := poll(pollCtx, countryID, trackedIDs)
				cancelPoll()
				if err != nil && ctx.Err() == nil {
					log.Printf("War Era feed poll failed for %s: %v", countryID, err)
				}
			}
		}

		// After country polls, prune expired deliveries at most once per day after success.
		// Failures leave the timestamp unchanged so the next cycle can retry.
		now := time.Now()
		if ctx.Err() == nil && now.Sub(lastFeedCleanup) >= 24*time.Hour {
			cleanupCtx, cancel := context.WithTimeout(ctx, time.Minute)
			deleted, err := store.pruneExpiredFeedDeliveries(cleanupCtx, now)
			cancel()

			if err != nil {
				log.Printf("War Era feed cleanup failed after deleting %d rows: %v", deleted, err)
			} else {
				lastFeedCleanup = now
				if deleted > 0 {
					log.Printf("War Era feed cleanup deleted %d expired delivery rows", deleted)
				}
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
