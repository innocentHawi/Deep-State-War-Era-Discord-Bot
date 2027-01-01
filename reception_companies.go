package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// receptionPendingSelection requires the expected saved state, current picker token, and unexpired deadline.
func receptionPendingSelection(
	ticket *receptionTicket,
	parts []string,
	state string,
) (*receptionVerification, error) {
	selection := ticket.Verification
	if selection == nil || selection.State != state ||
		len(parts) != 3 || parts[2] != selection.Code {
		return nil, fmt.Errorf("this selection was replaced; start from Link War Era account again")
	}
	if !time.Now().Before(selection.ExpiresAt) {
		return nil, fmt.Errorf("this selection expired; start from Link War Era account again")
	}
	return selection, nil
}

// receptionRandomCode creates a fresh token from eight random bytes with a state-specific prefix.
func receptionRandomCode(prefix string) (string, error) {
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("a verification code couldn't be generated; please retry")
	}
	return prefix + hex.EncodeToString(random), nil
}

// loadTicketCompanyPage fetches one company page and prepares choices owned by the selected player.
func (r *receptionService) loadTicketCompanyPage(
	ctx context.Context,
	ticket *receptionTicket,
	player receptionPlayer,
	cursor string,
) error {
	// Request up to twenty-five entries and pass a cursor only when advancing pages.
	input := map[string]any{
		"userId":  player.ID,
		"perPage": 25,
	}
	if cursor != "" {
		input["cursor"] = cursor
	}

	// Keep entries as raw JSON because the API may return either IDs or objects.
	var page struct {
		Items      []json.RawMessage `json:"items"`
		NextCursor string            `json:"nextCursor"`
	}
	if err := r.api.get(ctx, "company.getCompanies", input, &page); err != nil {
		return fmt.Errorf("company listing failed: %w", err)
	}
	// Require an items array and reject a cursor that would repeat the same page.
	if page.Items == nil {
		return fmt.Errorf("War Era returned an incomplete company list")
	}
	if cursor != "" && page.NextCursor == cursor {
		return fmt.Errorf("War Era returned a repeated company cursor; please retry later")
	}

	// Accept either supported entry shape, require an ID, and remove duplicates in page order.
	ids := make([]string, 0, len(page.Items))
	for _, raw := range page.Items {
		var id string
		if err := json.Unmarshal(raw, &id); err != nil {
			var item struct {
				ID string `json:"_id"`
			}
			if err := json.Unmarshal(raw, &item); err != nil {
				return fmt.Errorf("War Era returned an invalid company entry")
			}
			id = item.ID
		}
		if id == "" {
			return fmt.Errorf("War Era returned a company without an ID")
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}

	companies := make([]receptionCompany, len(ids))
	failures := make([]error, len(ids))
	workerCount := min(4, len(ids))

	// Fetch company details with at most four workers writing to separate result indexes.
	var workers sync.WaitGroup
	for worker := range workerCount {
		workers.Add(1)
		go func(offset int) {
			defer workers.Done()
			for i := offset; i < len(ids); i += workerCount {
				companies[i], failures[i] = r.api.getReceptionCompany(ctx, ids[i])
			}
		}(worker)
	}
	workers.Wait()

	// Require successful lookups and offer only companies currently owned by this player.
	choices := make([]receptionCompany, 0, len(companies))
	candidateIDs := make([]string, 0, len(companies))
	for i, company := range companies {
		if failures[i] != nil {
			return failures[i]
		}
		if company.Owner == player.ID {
			choices = append(choices, company)
			candidateIDs = append(candidateIDs, company.ID)
		}
	}

	// Save candidate IDs and the next cursor; display details remain only in memory for this reply.
	verification := &receptionVerification{
		PlayerID:          player.ID,
		Username:          player.Username,
		CountryID:         player.Country,
		State:             "select-company",
		CandidateIDs:      candidateIDs,
		CompanyChoices:    choices,
		NextCompanyCursor: page.NextCursor,
		ExpiresAt:         time.Now().UTC().Add(30 * time.Minute),
	}

	// An empty first and final page needs staff review; an empty later final page keeps the prior picker.
	if len(choices) == 0 && page.NextCursor == "" {
		if cursor != "" {
			return fmt.Errorf("no owned companies were found on this page; select from your previous page or start again")
		}
		verification.State = "manual-review"
		ticket.Verification = verification
		return nil
	}

	// A fresh token replaces older pickers when this page becomes the current selection.
	code, err := receptionRandomCode("SEL-")
	if err != nil {
		return err
	}
	verification.Code = code
	ticket.Verification = verification
	return nil
}

// selectTicketCompany validates the current picker and creates a company-rename challenge.
func (r *receptionService) selectTicketCompany(
	ctx context.Context,
	ticket *receptionTicket,
	event *discordgo.InteractionCreate,
	parts []string,
) error {
	selection, err := receptionPendingSelection(ticket, parts, "select-company")
	if err != nil {
		return err
	}

	// Accept exactly one ID from the candidate list stored for this picker.
	values := event.MessageComponentData().Values
	if len(values) != 1 || !slices.Contains(selection.CandidateIDs, values[0]) {
		return fmt.Errorf("choose a company from your current list")
	}

	// Recheck ownership through War Era before issuing a challenge for the selected company.
	company, err := r.api.getReceptionCompany(ctx, values[0])
	if err != nil {
		return err
	}
	if company.Owner != selection.PlayerID {
		return fmt.Errorf("that company is no longer owned by the selected player; start again")
	}

	code, err := receptionRandomCode("DS-")
	if err != nil {
		return err
	}

	// Replace the picker state with a thirty-minute ownership challenge for this company.
	ticket.Verification = &receptionVerification{
		PlayerID:  selection.PlayerID,
		Username:  selection.Username,
		CountryID: selection.CountryID,
		CompanyID: company.ID,
		Code:      code,
		State:     "challenge",
		ExpiresAt: time.Now().UTC().Add(30 * time.Minute),
	}
	return nil
}

// receptionVerificationComponents builds challenge buttons, player/company pickers, and company pagination.
func receptionVerificationComponents(
	ownerID string,
	verification *receptionVerification,
) []discordgo.MessageComponent {
	components := []discordgo.MessageComponent{}
	if verification == nil {
		return components
	}

	switch verification.State {
	case "select-method":
		// Bind both method choices to the applicant and current selection token.
		return []discordgo.MessageComponent{
			discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.Button{
						Label: "Rename a company",
						Style: discordgo.PrimaryButton,
						CustomID: receptionVerificationPrefix +
							"method-company:" + ownerID + ":" + verification.Code,
					},
					discordgo.Button{
						Label: "Donate to my country",
						Style: discordgo.SecondaryButton,
						CustomID: receptionVerificationPrefix +
							"method-donation:" + ownerID + ":" + verification.Code,
						Disabled: !verification.DonationEnabled,
					},
				},
			},
		}

	case "donation-challenge":
		// Submit verification for the current saved donation challenge without requesting another donation.
		return []discordgo.MessageComponent{
			discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.Button{
						Label: "Verify donation",
						Style: discordgo.SuccessButton,
						CustomID: receptionVerificationPrefix +
							"donation-complete:" + ownerID + ":" + verification.Code,
					},
				},
			},
		}

	// The verification button carries the applicant ID and current challenge token.
	case "challenge":
		return []discordgo.MessageComponent{
			discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.Button{
						Label: "Verify",
						Style: discordgo.SuccessButton,
						CustomID: receptionVerificationPrefix + "complete:" +
							ownerID + ":" + verification.Code,
					},
				},
			},
		}

	// Both picker types share layout and token binding, but submit different action names.
	case "select-player", "select-company":
		options := make([]discordgo.SelectMenuOption, 0, len(verification.CandidateIDs))
		action := "select"
		placeholder := "Choose your War Era player"

		for _, player := range verification.Candidates {
			options = append(options, discordgo.SelectMenuOption{
				Label:       receptionChoiceLabel(player.Username, player.ID),
				Value:       player.ID,
				Description: "Player ID " + player.ID,
			})
		}

		if verification.State == "select-company" {
			action = "company"
			placeholder = "Choose a company you can rename"
			for _, company := range verification.CompanyChoices {
				options = append(options, discordgo.SelectMenuOption{
					Label:       receptionChoiceLabel(company.Name, company.ID),
					Value:       company.ID,
					Description: "Company ID " + company.ID,
				})
			}
		}

		// Do not create an empty select menu; a company page can still offer a next-page button.
		if len(options) > 0 {
			components = append(components, discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.SelectMenu{
						CustomID: receptionVerificationPrefix + action + ":" +
							ownerID + ":" + verification.Code,
						Placeholder: placeholder,
						MaxValues:   1,
						Options:     options,
					},
				},
			})
		}

		// Offer pagination only when War Era supplied a cursor for another company page.
		if verification.State == "select-company" &&
			verification.NextCompanyCursor != "" {
			components = append(components, discordgo.ActionsRow{
				Components: []discordgo.MessageComponent{
					discordgo.Button{
						Label: "Next company page",
						Style: discordgo.SecondaryButton,
						CustomID: receptionVerificationPrefix + "companies-next:" +
							ownerID + ":" + verification.Code,
					},
				},
			})
		}
	}
	return components
}

// receptionChoiceLabel uses the ID for blank names and limits display labels to forty-nine runes.
func receptionChoiceLabel(name, fallback string) string {
	if name == "" {
		name = fallback
	}
	characters := []rune(name)
	if len(characters) > 49 {
		return string(characters[:48]) + "…"
	}
	return name
}
