package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// warEraEvent maps an event's identity, associated countries, creation time, and payload.
// Data stays as raw JSON so callers can decode fields for the specific event type.
type warEraEvent struct {
	ID        string          `json:"_id"`
	Countries []string        `json:"countries"`
	CreatedAt time.Time       `json:"createdAt"`
	Data      json.RawMessage `json:"data"`
}

// warEraEventPage holds one page of events and the cursor supplied for a following page.
type warEraEventPage struct {
	Items      []warEraEvent `json:"items"`
	NextCursor string        `json:"nextCursor"`
}

// getCountryEvents fetches and validates one page of events for a country.
// Pass an empty cursor for the first page; this method does not fetch later pages automatically.
func (api *warEraClient) getCountryEvents(
	ctx context.Context,
	countryID string,
	cursor string,
) (warEraEventPage, error) {
	// Request up to fifty events. omitempty excludes the cursor on the initial request.
	input := struct {
		CountryID string `json:"countryId"`
		Limit     int    `json:"limit"`
		Cursor    string `json:"cursor,omitempty"`
	}{
		CountryID: countryID,
		Limit:     50,
		Cursor:    cursor,
	}

	var page warEraEventPage
	// Reuse the shared client's authentication, context handling, and response decoding.
	if err := api.get(ctx, "event.getEventsPaginated", input, &page); err != nil {
		return warEraEventPage{}, err
	}
	// An empty array is valid; a missing or null items field indicates an invalid response.
	if page.Items == nil {
		return warEraEventPage{}, fmt.Errorf("War Era returned no event items array")
	}
	// Require an ID and creation time for every event before returning the page to the caller.
	for _, event := range page.Items {
		if event.ID == "" || event.CreatedAt.IsZero() {
			return warEraEventPage{}, fmt.Errorf("War Era returned an event without an ID or creation time")
		}
	}
	return page, nil
}

// getNewCountryEvents reads from the newest event back to the saved checkpoint.
// It returns new events oldest first and the checkpoint to save after delivery.
func (api *warEraClient) getNewCountryEvents(
	ctx context.Context,
	countryID string,
	checkpoint string,
) (events []warEraEvent, nextCheckpoint string, err error) {
	// Bound the number of requests made while searching for the saved event.
	const maxPages = 10

	var cursor string
	seenCursors := make(map[string]bool)
	seenEvents := make(map[string]bool)

	for pageNumber := 0; pageNumber < maxPages; pageNumber++ {
		page, err := api.getCountryEvents(ctx, countryID, cursor)
		if err != nil {
			return nil, checkpoint, err
		}

		// The newest event becomes the next checkpoint once delivery succeeds.
		if pageNumber == 0 && len(page.Items) > 0 {
			nextCheckpoint = page.Items[0].ID
		}

		if checkpoint == "" {
			// First poll. Save the baseline without posting historical events.
			return nil, nextCheckpoint, nil
		}

		for _, event := range page.Items {
			if event.ID == checkpoint {
				// The checkpoint itself was already handled; deliver newer events oldest first.
				slices.Reverse(events)
				return events, nextCheckpoint, nil
			}
			// Avoid duplicate events when pages overlap.
			if !seenEvents[event.ID] {
				events = append(events, event)
				seenEvents[event.ID] = true
			}
		}

		if page.NextCursor == "" {
			break
		}
		// Reject a repeated cursor rather than following a pagination loop.
		if seenCursors[page.NextCursor] {
			return nil, checkpoint, fmt.Errorf(
				"War Era repeated a pagination cursor for country %s", countryID,
			)
		}
		seenCursors[page.NextCursor] = true
		cursor = page.NextCursor
	}

	// Keep the old checkpoint and return no partial batch if the search cannot reach it.
	return nil, checkpoint, fmt.Errorf(
		"feed checkpoint %s for country %s was not found within %d pages",
		checkpoint, countryID, maxPages,
	)
}

// formatWarEraEvent builds a feed post with a title, creation time, and tracked country names.
func formatWarEraEvent(
	event warEraEvent,
	countryNames map[string]string,
	trackedCountryNames []string,
) string {
	// Decode the fields used by supported event types; pointers preserve a genuine zero amount.
	var data struct {
		Type            string   `json:"type"`
		Country         string   `json:"country"`
		AllianceName    string   `json:"allianceName"`
		FromCountry     string   `json:"fromCountry"`
		ToCountry       string   `json:"toCountry"`
		AttackerCountry string   `json:"attackerCountry"`
		DefenderCountry string   `json:"defenderCountry"`
		Amount          *float64 `json:"amount"`
		Money           *float64 `json:"money"`
	}

	// Keep a generic title when the payload cannot be decoded or has no event type.
	title := "New War Era event"
	detailed := false

	if err := json.Unmarshal(event.Data, &data); err == nil {
		if data.Type != "" {
			title = "War Era event · " + warEraEventLabel(data.Type)
		}

		// Only use a detailed title when the required countries resolve to known names.
		from := countryNames[data.FromCountry]
		to := countryNames[data.ToCountry]
		attacker := countryNames[data.AttackerCountry]
		defender := countryNames[data.DefenderCountry]

		switch data.Type {
		case "countryMoneyTransfer":
			// Accept either amount field, preferring amount when both are supplied.
			amount := data.Amount
			if amount == nil {
				amount = data.Money
			}
			switch {
			case from != "" && to != "" && amount != nil:
				// Show the direction and amount when all transfer details are available.
				title = fmt.Sprintf("%s transferred %s to %s",
					from, formatFeedAmount(*amount), to)
				detailed = true

			case from != "" && to != "":
				// Keep the known transfer direction even when the amount is missing.
				title = fmt.Sprintf("%s transferred money to %s", from, to)
				detailed = true

			default:
				// Name the country pair without guessing the transfer direction or amount.
				first, second := feedCountryPair(event.Countries, countryNames)
				if first != "" {
					title = fmt.Sprintf("Treasury transfer between %s and %s", first, second)
					detailed = true
				}
			}

		case "allianceMemberJoined":
			if country := countryNames[data.Country]; country != "" && data.AllianceName != "" {
				title = fmt.Sprintf("%s joined %s", country, data.AllianceName)
				detailed = true
			}

		case "allianceMemberLeft":
			// Use whichever confirmed details are available without guessing the missing member or alliance.
			country := countryNames[data.Country]
			switch {
			case country != "" && data.AllianceName != "":
				title = fmt.Sprintf("%s left %s", country, data.AllianceName)
				detailed = true
			case country != "":
				title = fmt.Sprintf("%s left an alliance", country)
				detailed = true
			case data.AllianceName != "":
				title = fmt.Sprintf("A member left %s", data.AllianceName)
				detailed = true
			}

		case "defensivePactBroken", "defensivePactFormed", "peaceMade":
			// Pair-based wording names both countries without assuming who initiated the event.
			first, second := feedCountryPair(event.Countries, countryNames)
			if first != "" {
				switch data.Type {
				case "defensivePactBroken":
					title = fmt.Sprintf("Defensive pact between %s and %s ended", first, second)
				case "defensivePactFormed":
					title = fmt.Sprintf("%s and %s formed a defensive pact", first, second)
				case "peaceMade":
					title = fmt.Sprintf("%s and %s made peace", first, second)
				}
				detailed = true
			}

		case "regionLiberated":
			// The country pair identifies the conflict without assigning the liberation to either side.
			first, second := feedCountryPair(event.Countries, countryNames)
			if first != "" {
				title = fmt.Sprintf(
					"Region liberated in a conflict involving %s and %s",
					first, second,
				)
				detailed = true
			}

		case "warDeclared":
			if attacker != "" && defender != "" {
				title = fmt.Sprintf("%s declared war on %s", attacker, defender)
				detailed = true
			}

		case "battleOpened", "battleEnded":
			if attacker != "" && defender != "" {
				status := "started"
				if data.Type == "battleEnded" {
					status = "ended"
				}
				title = fmt.Sprintf("Battle %s — %s vs %s", status, attacker, defender)
				detailed = true
			}

		case "regionTransfer":
			if from != "" && to != "" {
				title = fmt.Sprintf("%s transferred territory to %s", from, to)
				detailed = true
			}
		}
	}

	// Discord renders the Unix timestamp as a date and time in the viewer's timezone.
	post := fmt.Sprintf("**%s**\n<t:%d:f>", title, event.CreatedAt.Unix())

	// Unknown or incomplete events still show any associated countries with known names.
	if !detailed {
		var involved []string
		for _, id := range event.Countries {
			if name := countryNames[id]; name != "" {
				involved = append(involved, name)
			}
		}
		if len(involved) > 0 {
			post += "\nInvolved: " + strings.Join(involved, ", ")
		}
	}

	if len(trackedCountryNames) > 0 {
		post += "\nTracked: " + strings.Join(trackedCountryNames, ", ")
	}
	return post
}

// feedCountryPair resolves exactly two distinct countries with known names.
// The returned order does not imply which country initiated an event.
func feedCountryPair(ids []string, names map[string]string) (string, string) {
	if len(ids) != 2 || ids[0] == ids[1] {
		return "", ""
	}

	first, second := names[ids[0]], names[ids[1]]
	if first == "" || second == "" {
		return "", ""
	}
	return first, second
}

// formatFeedAmount adds thousands separators while preserving the formatted sign and fraction.
func formatFeedAmount(amount float64) string {
	// Format without an exponent and split off the fractional part before grouping digits.
	whole, fraction, hasFraction := strings.Cut(
		strconv.FormatFloat(amount, 'f', -1, 64), ".",
	)
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign = "-"
		whole = whole[1:]
	}
	// Insert commas from right to left, then restore the sign and optional fraction.
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if hasFraction {
		return sign + whole + "." + fraction
	}
	return sign + whole
}

// warEraEventLabel turns underscores and ASCII camel-case boundaries into spaced text.
func warEraEventLabel(eventType string) string {
	var label strings.Builder
	for i, char := range eventType {
		switch {
		case char == '_':
			label.WriteByte(' ')
		case i > 0 && char >= 'A' && char <= 'Z':
			// Separate and lowercase uppercase ASCII letters after the first character.
			label.WriteByte(' ')
			label.WriteRune(char + ('a' - 'A'))
		default:
			label.WriteRune(char)
		}
	}
	return label.String()
}
