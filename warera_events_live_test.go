package main

import (
	"context"
	"testing"
	"time"
)

func TestKenyaEventsLive(t *testing.T) {
	api := warEraClientFromEnv()
	if api == nil {
		t.Skip("set WARERA_API_KEY in this terminal to run the live check")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	const kenyaID = "6813b6d546e731854c7ac86e"
	page, err := api.getCountryEvents(ctx, kenyaID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) == 0 {
		t.Fatal("Kenya's event page was empty")
	}

	event := page.Items[0]
	t.Logf("received %d events, more pages available: %t",
		len(page.Items), page.NextCursor != "")
	t.Logf("first event: id=%s created=%s countries=%v data=%s",
		event.ID, event.CreatedAt, event.Countries, event.Data)

	// Reuse the country lookup to resolve IDs to names in the event preview.
	countries, err := api.getCountries(ctx)
	if err != nil {
		t.Fatal(err)
	}

	names := make(map[string]string, len(countries))
	for _, country := range countries {
		names[country.ID] = country.Name
	}

	// Log the formatted Discord post without sending a message to Discord.
	t.Logf("Discord preview:\n%s",
		formatWarEraEvent(event, names, []string{"Kenya"}))

	// The first poll should establish a checkpoint without returning historical posts.
	events, baseline, err := api.getNewCountryEvents(ctx, kenyaID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 || baseline == "" {
		t.Fatalf("expected an initial checkpoint with no posts, got %d events", len(events))
	}

	// Poll again from that checkpoint and log any events that arrived since the baseline.
	events, next, err := api.getNewCountryEvents(ctx, kenyaID, baseline)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("feed check: baseline=%s next=%s new events=%d",
		baseline, next, len(events))
}
