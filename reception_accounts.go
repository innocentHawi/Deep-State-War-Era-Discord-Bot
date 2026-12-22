package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// receptionAccountLink stores a server-specific link between a Discord member and a verified War Era player.
type receptionAccountLink struct {
	GuildID    string    `json:"guild_id"`
	DiscordID  string    `json:"discord_id"`
	PlayerID   string    `json:"player_id"`
	Username   string    `json:"username"`
	CountryID  string    `json:"country_id"`
	VerifiedAt time.Time `json:"verified_at"`
}

// loadReceptionAccountLink returns the saved link, or nil without an error for a missing row.
func (a *appwriteArtwork) loadReceptionAccountLink(
	ctx context.Context,
	guildID, discordID string,
) (*receptionAccountLink, error) {
	// Use a stable row ID for this server and Discord member.
	rowID := feedRowID("account-link", guildID, discordID)
	endpoint := a.accountLinksRowsURL + "/" + url.PathEscape(rowID)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)

	res, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	// Distinguish an absent link from a missing table or another lookup failure.
	if res.StatusCode == http.StatusNotFound {
		var detail struct {
			Type string `json:"type"`
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&detail); err == nil &&
			detail.Type == "row_not_found" {
			return nil, nil
		}
		return nil, fmt.Errorf("account links table or row lookup is unavailable")
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("load account link: HTTP %d", res.StatusCode)
	}

	// Decode direct row fields with a 64 KiB limit and verify the link's identity and verification time.
	var link receptionAccountLink
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&link); err != nil {
		return nil, err
	}
	if link.GuildID != guildID || link.DiscordID != discordID ||
		link.PlayerID == "" || link.VerifiedAt.IsZero() {
		return nil, fmt.Errorf("saved account link is incomplete or has mismatched ownership")
	}
	return &link, nil
}

// recordReceptionAccountLink creates a verified link without overwriting an existing row on conflict.
func (a *appwriteArtwork) recordReceptionAccountLink(
	ctx context.Context,
	ticket receptionTicket,
) error {
	// Only completed ownership verification can produce a saved account link.
	verification := ticket.Verification
	if verification == nil || verification.State != "verified" ||
		verification.VerifiedAt.IsZero() {
		return fmt.Errorf("account ownership must be verified before linking")
	}

	link := receptionAccountLink{
		GuildID:    ticket.GuildID,
		DiscordID:  ticket.OwnerID,
		PlayerID:   verification.PlayerID,
		Username:   verification.Username,
		CountryID:  verification.CountryID,
		VerifiedAt: verification.VerifiedAt,
	}

	// Create the row with structured link fields rather than reception's JSON value column.
	rowID := feedRowID("account-link", ticket.GuildID, ticket.OwnerID)
	body, err := json.Marshal(map[string]any{
		"rowId": rowID,
		"data":  link,
	})
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(
		ctx, http.MethodPost, a.accountLinksRowsURL, bytes.NewReader(body),
	)
	if err != nil {
		return err
	}
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)
	req.Header.Set("Content-Type", "application/json")

	res, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusCreated {
		return nil
	}
	if res.StatusCode != http.StatusConflict {
		return fmt.Errorf("save account link: HTTP %d", res.StatusCode)
	}

	// A repeated request for the same established link is successful.
	existing, err := a.loadReceptionAccountLink(
		ctx, ticket.GuildID, ticket.OwnerID,
	)
	if err != nil {
		return err
	}
	if existing != nil && existing.PlayerID == verification.PlayerID {
		return nil
	}
	// Report conflicting links for staff review instead of replacing their ownership.
	if existing != nil {
		return fmt.Errorf("your Discord account already has a different War Era account linked; contact staff")
	}

	return fmt.Errorf("that War Era account is already linked to another Discord member; contact staff")
}
