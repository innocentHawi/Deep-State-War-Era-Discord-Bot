package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// receptionTicket holds the ticket details stored as JSON in a reception-state row's value column.
type receptionTicket struct {
	GuildID   string `json:"guild_id"`
	OwnerID   string `json:"owner_id"`
	ChannelID string `json:"channel_id"`
	Status    string `json:"status"`
	Number    int64  `json:"number"` // Server-specific number assigned from the Appwrite counter.
	// Optional IDs are stored in the ticket JSON inside value, requiring no new Appwrite columns.
	ControlMessageID string `json:"control_message_id,omitempty"` // Discord message containing ticket controls.
	LastActorID      string `json:"last_actor_id,omitempty"`      // User responsible for the last recorded ticket action.
	// Store optional verification details inside the existing ticket JSON value.
	Verification *receptionVerification `json:"verification,omitempty"`
	// Save a compact citizen-admission result for display on the ticket card.
	Citizen *receptionCitizenStatus `json:"citizen,omitempty"`
}

// receptionRequest shares JSON encoding, authentication, and context handling for ticket requests.
// Callers must close the returned response body.
func (a *appwriteArtwork) receptionRequest(
	ctx context.Context,
	method, rowID string,
	payload any,
) (*http.Response, error) {
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}

	// POST creates a row at the table endpoint; other methods address an escaped row ID.
	endpoint := a.receptionStateRowsURL
	if method != http.MethodPost {
		endpoint += "/" + url.PathEscape(rowID)
	}

	req, err := http.NewRequestWithContext(
		ctx, method, endpoint, bytes.NewReader(body),
	)
	if err != nil {
		return nil, err
	}
	// Reuse the configured HTTP client and Appwrite project credentials.
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return a.client.Do(req)
}

// A create conflict means another request already reserved this owner's ticket.
func (a *appwriteArtwork) reserveReceptionTicket(
	ctx context.Context,
	rowID string,
	ticket receptionTicket,
) (bool, error) {
	// Store the ticket JSON as text inside the row's existing value column.
	value, err := json.Marshal(ticket)
	if err != nil {
		return false, err
	}

	res, err := a.receptionRequest(ctx, http.MethodPost, rowID, map[string]any{
		"rowId": rowID,
		"data":  map[string]string{"value": string(value)},
	})
	if err != nil {
		return false, err
	}
	defer res.Body.Close()

	// A conflict is an unsuccessful reservation without an error; only HTTP 201 confirms creation.
	if res.StatusCode == http.StatusConflict {
		return false, nil
	}
	if res.StatusCode != http.StatusCreated {
		return false, fmt.Errorf("reserve reception ticket: HTTP %d", res.StatusCode)
	}
	return true, nil
}

// loadReceptionTicket reads a row and decodes the ticket JSON contained in its value column.
func (a *appwriteArtwork) loadReceptionTicket(
	ctx context.Context,
	rowID string,
) (receptionTicket, error) {
	var ticket receptionTicket
	res, err := a.receptionRequest(ctx, http.MethodGet, rowID, nil)
	if err != nil {
		return ticket, err
	}
	defer res.Body.Close()

	// Missing rows and other unsuccessful responses are returned as errors.
	if res.StatusCode != http.StatusOK {
		return ticket, fmt.Errorf("load reception ticket: HTTP %d", res.StatusCode)
	}

	// Limit the outer row response to 64 KiB before decoding the nested ticket value.
	var row struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&row); err != nil {
		return ticket, err
	}
	err = json.Unmarshal([]byte(row.Value), &ticket)
	return ticket, err
}

// saveReceptionTicket updates an existing ticket row using PATCH.
func (a *appwriteArtwork) saveReceptionTicket(
	ctx context.Context,
	rowID string,
	ticket receptionTicket,
) error {
	value, err := json.Marshal(ticket)
	if err != nil {
		return err
	}

	// Change the value column while leaving the row's other fields untouched.
	res, err := a.receptionRequest(ctx, http.MethodPatch, rowID, map[string]any{
		"data": map[string]string{"value": string(value)},
	})
	if err != nil {
		return err
	}
	defer res.Body.Close()

	// Only HTTP 200 confirms that the ticket update succeeded.
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("save reception ticket: HTTP %d", res.StatusCode)
	}
	return nil
}

// numberReceptionTicket assigns an unnumbered ticket the next server counter value and saves it.
func (a *appwriteArtwork) numberReceptionTicket(
	ctx context.Context,
	rowID string,
	ticket *receptionTicket,
) error {
	// Preserve a number already assigned to this ticket.
	if ticket.Number > 0 {
		return nil
	}

	// Increment the server's last_ticket_number attribute through Appwrite's increment endpoint.
	counterID := "counter-" + ticket.GuildID
	endpoint := a.receptionStateRowsURL + "/" +
		url.PathEscape(counterID) + "/last_ticket_number/increment"

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPatch,
		endpoint,
		bytes.NewBufferString(`{"value":1}`),
	)
	if err != nil {
		return err
	}
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)
	req.Header.Set("Content-Type", "application/json")

	res, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("increment ticket counter: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		// Read up to 4 KiB of Appwrite error details; keep the HTTP status even if decoding fails.
		var detail struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&detail)
		return fmt.Errorf(
			"increment ticket counter: HTTP %d, type=%s, message=%s",
			res.StatusCode, detail.Type, detail.Message,
		)
	}

	// Limit decoding to 64 KiB and require a positive counter value.
	var counter struct {
		LastTicketNumber int64 `json:"last_ticket_number"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&counter); err != nil {
		return err
	}
	if counter.LastTicketNumber < 1 {
		return fmt.Errorf("Appwrite returned an invalid ticket number")
	}

	// Persist the assigned number in the ticket row after incrementing the separate counter.
	ticket.Number = counter.LastTicketNumber
	return a.saveReceptionTicket(ctx, rowID, *ticket)
}

// readEmbassyState decodes a record from Reception State's JSON value column.
// A missing row returns false without an error; other lookup failures remain errors.
func (a *appwriteArtwork) readEmbassyState(
	ctx context.Context,
	rowID string,
	target any,
) (bool, error) {
	res, err := a.receptionRequest(ctx, http.MethodGet, rowID, nil)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()

	// Distinguish an absent record from a missing table or another 404 response.
	if res.StatusCode == http.StatusNotFound {
		var detail struct {
			Type string `json:"type"`
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&detail); err == nil &&
			detail.Type == "row_not_found" {
			return false, nil
		}
		return false, fmt.Errorf("embassy storage lookup is unavailable")
	}
	if res.StatusCode != http.StatusOK {
		return false, fmt.Errorf("read embassy state: HTTP %d", res.StatusCode)
	}

	// Limit the outer response to 64 KiB, then decode its nested value into the caller's target.
	var row struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&row); err != nil {
		return false, err
	}
	if err := json.Unmarshal([]byte(row.Value), target); err != nil {
		return false, err
	}
	return true, nil
}

// createOnly reserves a new record and returns false on a creation conflict.
func (a *appwriteArtwork) writeEmbassyState(
	ctx context.Context,
	rowID string,
	value any,
	createOnly bool,
) (bool, error) {
	// Encode the record as JSON text and enforce the stored value's size limit before sending.
	encoded, err := json.Marshal(value)
	if err != nil {
		return false, err
	}
	if len(encoded) > 4096 {
		return false, fmt.Errorf("embassy record exceeds the stored value limit")
	}

	// PUT saves a record by ID; POST reserves a new row without overwriting a conflict.
	method := http.MethodPut
	payload := map[string]any{
		"data": map[string]string{"value": string(encoded)},
	}
	if createOnly {
		method = http.MethodPost
		payload["rowId"] = rowID
	}

	res, err := a.receptionRequest(ctx, method, rowID, payload)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()

	if createOnly && res.StatusCode == http.StatusConflict {
		return false, nil
	}
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return false, fmt.Errorf("write embassy state: HTTP %d", res.StatusCode)
	}
	return true, nil
}
