package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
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
	// Decode only the payload fields needed for the confirmed alliance-join event.
	var data struct {
		Type         string `json:"type"`
		Country      string `json:"country"`
		AllianceName string `json:"allianceName"`
	}

	// Keep a generic title when the payload cannot be decoded or has no event type.
	title := "New War Era event"
	if err := json.Unmarshal(event.Data, &data); err == nil {
		switch {
		case data.Type == "allianceMemberJoined" && data.AllianceName != "":
			// Resolve the country ID, using a readable fallback if its name is unknown.
			country := countryNames[data.Country]
			if country == "" {
				country = "A country"
			}
			title = fmt.Sprintf("%s joined %s", country, data.AllianceName)
		case data.Type != "":
			// Other event types still appear in the feed with a readable type label.
			title = "War Era event · " + warEraEventLabel(data.Type)
		}
	}

	// Discord renders the Unix timestamp as a date and time in the viewer's timezone.
	post := fmt.Sprintf("**%s**\n<t:%d:f>", title, event.CreatedAt.Unix())
	if len(trackedCountryNames) > 0 {
		post += "\nTracked: " + strings.Join(trackedCountryNames, ", ")
	}
	return post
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
