package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// receptionSettings maps the saved channels, ticket category, and staff roles for a server.
type receptionSettings struct {
	ReceptionChannelID string   `json:"reception_channel_id"`
	TicketCategoryID   string   `json:"ticket_category_id"`
	StaffRoleIDs       []string `json:"staff_role_ids"`
	LogChannelID       string   `json:"log_channel_id"`
	// Enable the optional in-game donation ownership-verification method.
	DonationVerificationEnabled bool `json:"donation_verification_enabled"`
	// Citizen admission settings control the role bundle and rendered welcome announcement.
	CitizenEnabled               bool     `json:"citizen_enabled"`
	CitizenRoleIDs               []string `json:"citizen_role_ids"`
	CitizenAnnouncementChannelID string   `json:"citizen_announcement_channel_id"`
	CitizenAnnouncementText      string   `json:"citizen_announcement_text"`
	// Embassy access settings are required and validated only when embassies are enabled.
	// Optional opening template; blank text uses the default announcement.
	EmbassyAnnouncementText string   `json:"embassy_announcement_text"`
	EmbassyEnabled          bool     `json:"embassy_enabled"`
	EmbassyCategoryID       string   `json:"embassy_category_id"`
	DiplomatRoleID          string   `json:"diplomat_role_id"`
	UnverifiedRoleID        string   `json:"unverified_role_id"` // Removed only after embassy access and Diplomat assignment succeed.
	EmbassyStaffRoleIDs     []string `json:"embassy_staff_role_ids"`
}

// loadReceptionSettings reads and validates the server's settings from Appwrite.
func (a *appwriteArtwork) loadReceptionSettings(
	ctx context.Context,
	guildID string,
) (*receptionSettings, error) {
	// Give the complete lookup a ten-second deadline and release its timer on return.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// Each server uses a settings row identified by its guild ID.
	rowID := "settings-" + guildID
	endpoint := a.receptionStateRowsURL + "/" + url.PathEscape(rowID)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	// Reuse the configured Appwrite project's authentication details.
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)

	res, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("read reception settings: %w", err)
	}
	defer res.Body.Close()

	// Missing rows and other unsuccessful responses are configuration errors.
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(
			"read reception settings row %s: HTTP %d",
			rowID, res.StatusCode,
		)
	}

	// Decode the outer row with a 64 KiB read limit; value contains another JSON document.
	var row struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&row); err != nil {
		return nil, fmt.Errorf("decode reception settings row: %w", err)
	}

	var settings receptionSettings
	if err := json.Unmarshal([]byte(row.Value), &settings); err != nil {
		return nil, fmt.Errorf("decode reception settings value: %w", err)
	}

	// Require every channel/category setting and at least one staff role before returning settings.
	if settings.ReceptionChannelID == "" ||
		settings.TicketCategoryID == "" ||
		settings.LogChannelID == "" ||
		len(settings.StaffRoleIDs) == 0 {
		return nil, fmt.Errorf("reception settings require channels, a category, and staff roles")
	}

	// Apply the same ID-format check to the channels, category, and every staff role.
	ids := []string{
		settings.ReceptionChannelID,
		settings.TicketCategoryID,
		settings.LogChannelID,
	}
	ids = append(ids, settings.StaffRoleIDs...)

	// Require enabled embassy settings and include their IDs in the shared format validation.
	if settings.EmbassyEnabled {
		// Require Unverified and include it in the shared Discord ID-format checks.
		if settings.UnverifiedRoleID == "" {
			return nil, fmt.Errorf("enabled embassies require the Unverified role")
		}
		ids = append(ids, settings.UnverifiedRoleID)

		if settings.EmbassyCategoryID == "" ||
			settings.DiplomatRoleID == "" ||
			len(settings.EmbassyStaffRoleIDs) == 0 {
			return nil, fmt.Errorf("enabled embassies require a category, Diplomat role, and default access roles")
		}

		ids = append(ids, settings.EmbassyCategoryID, settings.DiplomatRoleID)
		ids = append(ids, settings.EmbassyStaffRoleIDs...)
	}

	for _, id := range ids {
		if !validReceptionDiscordID(id) {
			return nil, fmt.Errorf("reception settings contain an invalid Discord ID")
		}
	}

	return &settings, nil
}

// validReceptionDiscordID checks for 17–20 ASCII digits; it does not verify the resource exists in Discord.
func validReceptionDiscordID(id string) bool {
	if len(id) < 17 || len(id) > 20 {
		return false
	}
	for _, character := range id {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}
