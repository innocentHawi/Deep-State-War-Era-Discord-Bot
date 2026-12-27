package main

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
)

// receptionEligibility stores the admission-check result separately from account ownership verification.
type receptionEligibility struct {
	State       string    `json:"state"`
	CountryName string    `json:"country_name,omitempty"`
	CountryCode string    `json:"country_code,omitempty"` // Country code used when building the embassy flag and name.
	Positions   []string  `json:"positions,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	CheckedAt   time.Time `json:"checked_at"`
}

// receptionGovernment maps elected leaders, appointed officials, and optional congress membership.
type receptionGovernment struct {
	Country         string            `json:"country"`
	President       string            `json:"president"`
	VicePresident   string            `json:"vicePresident"`
	CongressMembers []string          `json:"congressMembers"`
	CustomTitles    map[string]string `json:"customTitles"`
	Ministers       []struct {
		User        string `json:"user"`
		Title       string `json:"title"`
		CustomTitle string `json:"customTitle"`
	} `json:"ministers"`
}

// Use the latest verified profile's citizenship when calling this method.
func (r *receptionService) checkReceptionEligibility(
	ctx context.Context,
	ticket *receptionTicket,
) {
	// Eligibility applies only after ownership verification has a recorded completion time.
	verification := ticket.Verification
	if verification == nil || verification.State != "verified" ||
		verification.VerifiedAt.IsZero() {
		return
	}

	// Default to pending so failed or incomplete API lookups never imply eligibility.
	result := &receptionEligibility{
		State:     "pending",
		Reason:    "Government eligibility couldn't be confirmed. Please retry or contact staff.",
		CheckedAt: time.Now().UTC(),
	}
	verification.Eligibility = result

	// Kenyan citizens follow the reception staff admission path without a foreign-government lookup.
	if verification.CountryID == kenyaFeedCountryID {
		result.State = "citizen"
		result.CountryName = "Kenya"
		result.Reason = ""
		return
	}

	// Resolve the verified profile's current country before checking its government.
	countries, err := r.api.getCountries(ctx)
	if err != nil {
		log.Printf("Reception country lookup failed: %v", err)
		return
	}
	for _, country := range countries {
		if country.ID == verification.CountryID {
			result.CountryName = country.Name
			result.CountryCode = country.Code
			break
		}
	}
	if result.CountryName == "" {
		result.Reason = "The player's current country couldn't be resolved. Staff review is required."
		return
	}

	positions, err := r.api.getReceptionGovernmentPositions(
		ctx, verification.CountryID, verification.PlayerID,
	)
	if err != nil {
		log.Printf("Reception government check failed for %s: %v", verification.PlayerID, err)
		return
	}

	// Only a complete government check can produce review or eligible instead of pending.
	result.CheckedAt = time.Now().UTC()
	result.Reason = ""
	result.Positions = positions
	if len(positions) == 0 {
		result.State = "review"
		return
	}
	result.State = "eligible"
}

// getReceptionGovernmentPositions returns the player's offices only when required government rosters are complete.
func (api *warEraClient) getReceptionGovernmentPositions(
	ctx context.Context,
	countryID, playerID string,
) ([]string, error) {
	var government receptionGovernment
	if err := api.get(ctx, "government.getByCountryId", map[string]string{
		"countryId": countryID,
	}, &government); err != nil {
		return nil, err
	}
	// Require the requested country and an explicit appointed-official roster.
	if government.Country != countryID {
		return nil, fmt.Errorf("government response has a missing or mismatched country")
	}
	if government.Ministers == nil {
		return nil, fmt.Errorf("government response omitted the appointed-official roster")
	}

	// Use the primary congress roster when present; otherwise fetch seats from the fallback endpoint.
	congress := government.CongressMembers
	if congress == nil {
		var seats []struct {
			User string `json:"user"`
		}
		if err := api.get(ctx, "government.getCongressSeats", map[string]string{
			"countryId": countryID,
		}, &seats); err != nil {
			return nil, err
		}
		if seats == nil {
			return nil, fmt.Errorf("congress response returned no roster")
		}
		congress = make([]string, 0, len(seats))
		for _, seat := range seats {
			if seat.User == "" {
				return nil, fmt.Errorf("congress response contains an incomplete seat")
			}
			congress = append(congress, seat.User)
		}
	}

	// Include elected leadership positions, preserving any custom office titles.
	positions := make([]string, 0, 3)
	if government.President == playerID {
		positions = append(positions, receptionOfficeLabel(
			"President", government.CustomTitles["president"],
		))
	}
	if government.VicePresident == playerID {
		positions = append(positions, receptionOfficeLabel(
			"Vice President", government.CustomTitles["vicePresident"],
		))
	}

	// Convert known appointment codes to readable titles; unknown codes get a generic label.
	titles := map[string]string{
		"minOfEconomy":        "Minister of Economy",
		"minOfDefense":        "Minister of Defense",
		"minOfForeignAffairs": "Minister of Foreign Affairs",
		"minOfInterior":       "Minister of Interior",
		"minOfCommunication":  "Minister of Communication",
		"advisor":             "Government Advisor",
	}

	// Incomplete appointments invalidate the check; matching offices are added without duplicate labels.
	for _, minister := range government.Ministers {
		if minister.User == "" {
			return nil, fmt.Errorf("government response contains an incomplete appointment")
		}
		if minister.User != playerID {
			continue
		}
		title := titles[minister.Title]
		if title == "" {
			title = "Appointed Government Official"
		}
		label := receptionOfficeLabel(title, minister.CustomTitle)
		if !slices.Contains(positions, label) {
			positions = append(positions, label)
		}
	}

	// Congress membership is an additional office even when the player also holds another position.
	if slices.Contains(congress, playerID) {
		positions = append(positions, "Congress Member")
	}
	return positions, nil
}

// receptionOfficeLabel adds a distinct custom title without repeating an equivalent standard title.
func receptionOfficeLabel(title, customTitle string) string {
	customTitle = strings.TrimSpace(customTitle)
	if customTitle == "" || strings.EqualFold(title, customTitle) {
		return title
	}
	return title + " (" + customTitle + ")"
}

// receptionGovernmentEligibilityText formats the saved government result without a fresh lookup.
func receptionGovernmentEligibilityText(verification *receptionVerification) string {
	if verification == nil || verification.Eligibility == nil {
		return "Government eligibility is awaiting a check."
	}

	result := verification.Eligibility
	country := displayRegisteredUnitName(result.CountryName)
	switch result.State {
	case "citizen":
		return "**Kenya** · Reception staff will handle citizen admission."

	// Escape country and office names for display and show when the check was completed.
	case "eligible":
		positions := make([]string, 0, len(result.Positions))
		for _, position := range result.Positions {
			positions = append(positions, displayRegisteredUnitName(position))
		}
		summary := fmt.Sprintf(
			"**%s** · Eligible for embassy admission.\n"+
				"Government office · %s\nChecked <t:%d:R>.",
			country,
			strings.Join(positions, ", "),
			result.CheckedAt.Unix(),
		)
		return summary

	case "review":
		return "**" + country +
			"** · No current government office found. Reception staff can review the application."

	default:
		return "**Eligibility pending** · " + result.Reason
	}
}

// receptionEligibilityText includes saved embassy decisions regardless of the current government result.
func receptionEligibilityText(verification *receptionVerification) string {
	text := receptionGovernmentEligibilityText(verification)

	if verification != nil && verification.Embassy != nil {
		text += "\n\n" + receptionEmbassyText(verification.Embassy)
	}

	return text
}

// receptionEligibilityField adds admission information only for tickets with verified ownership.
func receptionEligibilityField(
	ticket *receptionTicket,
) *discordgo.MessageEmbedField {
	if ticket.Verification == nil || ticket.Verification.State != "verified" {
		return nil
	}
	return &discordgo.MessageEmbedField{
		Name:  "Admission",
		Value: receptionEligibilityText(ticket.Verification),
	}
}
