package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// Cooldowns apply per user in this process; daily slots apply per server in Appwrite.
const (
	mediaWriteCooldown = 10 * time.Second
	dailyMediaLimit    = 6
)

// Kenya uses UTC+3; quota row dates follow its local midnight.
var kenyaTime = time.FixedZone("EAT", 3*60*60)

// mediaHTTPError preserves an HTTP status through wrapped upload and delete errors.
type mediaHTTPError int

func (status mediaHTTPError) Error() string {
	return fmt.Sprintf("HTTP %d", int(status))
}

// startMediaWrite reserves a user's next write attempt unless their cooldown is active.
func (a *appwriteArtwork) startMediaWrite(userID string) bool {
	a.mediaWriteMu.Lock()
	defer a.mediaWriteMu.Unlock()

	now := time.Now()
	if a.mediaWriteAfter[userID].After(now) {
		return false
	}
	// Reading a nil map above is safe; initialize it before storing a deadline.
	if a.mediaWriteAfter == nil {
		a.mediaWriteAfter = make(map[string]time.Time)
	}
	// Remove expired entries so inactive users do not remain in the map indefinitely.
	for id, next := range a.mediaWriteAfter {
		if !next.After(now) {
			delete(a.mediaWriteAfter, id)
		}
	}
	a.mediaWriteAfter[userID] = now.Add(mediaWriteCooldown)
	return true
}

// Each row ID identifies one slot for a server and a date in Kenya.
// reserveMediaSlot returns the reserved ID or a message explaining why no slot was reserved.
func (a *appwriteArtwork) reserveMediaSlot(ctx context.Context, guildID, action string) (string, string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	day := time.Now().In(kenyaTime).Format("20060102")
	for slot := 1; slot <= dailyMediaLimit; slot++ {
		id := fmt.Sprintf("%s_%s_%d", guildID, day, slot)
		body := fmt.Sprintf(`{"rowId":%q,"data":{"action":%q}}`, id, action)

		// Creating the same row ID twice conflicts, preventing overlapping claims on a slot.
		status, errorType, err := a.mediaSlotRequest(ctx, http.MethodPost, "", body)
		if err == nil && status == http.StatusCreated {
			return id, ""
		}
		if err == nil && status == http.StatusConflict && errorType == "row_already_exists" {
			continue
		}

		log.Printf("Could not reserve media slot %s (HTTP %d, %q): %v", id, status, errorType, err)
		return "", "Deep State couldn't check the artwork quota. Try again shortly."
	}

	return "", "This server has used all six artwork changes for today. The limit resets at midnight Kenya time."
}

// releaseUnusedMediaSlot releases a slot for an unused write or a confirmed rejection.
// Uncertain network failures and other statuses keep the slot reserved.
func (a *appwriteArtwork) releaseUnusedMediaSlot(ctx context.Context, id string, writeErr error) {
	if writeErr != nil {
		var status mediaHTTPError
		if !errors.As(writeErr, &status) {
			return
		}
		switch status {
		case 400, 401, 403, 404, 409, 413, 415, 422, 429:
			// The service rejected the write, so this slot can be used again.
		default:
			return
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	status, errorType, err := a.mediaSlotRequest(ctx, http.MethodDelete, "/"+id, "")
	if err != nil || status != http.StatusNoContent {
		log.Printf("Could not release media slot %s (HTTP %d, %q): %v", id, status, errorType, err)
	}
}

// mediaSlotRequest sends an authenticated quota-row request and returns its status and error type.
func (a *appwriteArtwork) mediaSlotRequest(
	ctx context.Context,
	method, suffix, body string,
) (int, string, error) {
	req, err := http.NewRequestWithContext(
		ctx, method, a.quotaRowsURL+suffix, strings.NewReader(body),
	)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := a.client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()

	// Read at most 4 KiB of error details; keep the status even if decoding fails.
	var detail struct {
		Type string `json:"type"`
	}
	if res.StatusCode >= 400 {
		_ = json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&detail)
	}
	return res.StatusCode, detail.Type, nil
}
