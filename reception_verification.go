package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Prefix identifies verification buttons and forms; custom IDs carry the action and applicant ID.
const receptionVerificationPrefix = "deepstate:reception:verify:"

// receptionVerification stores the submitted account, ownership challenge, and review state in the ticket JSON.
type receptionVerification struct {
	PlayerID   string    `json:"player_id"`
	Username   string    `json:"username"`
	CountryID  string    `json:"country_id"`
	CompanyID  string    `json:"company_id,omitempty"`
	Code       string    `json:"code,omitempty"`
	ExpiresAt  time.Time `json:"expires_at,omitempty"`
	VerifiedAt time.Time `json:"verified_at,omitempty"`
	State      string    `json:"state"`
	// Retain the chosen verification method and its donation challenge in the ticket JSON.
	Method          string                      `json:"method,omitempty"`
	Donation        *receptionDonationChallenge `json:"donation,omitempty"`
	DonationEnabled bool                        `json:"donation_enabled,omitempty"`
	// Save admission eligibility alongside the account verification details in the ticket JSON.
	Eligibility *receptionEligibility `json:"eligibility,omitempty"`
	// Persist embassy admission progress alongside the eligibility result.
	Embassy *receptionEmbassyAdmission `json:"embassy,omitempty"`
	// Save candidate IDs for the current player or company picker so selections survive a restart.
	CandidateIDs      []string           `json:"candidate_ids,omitempty"`
	Candidates        []receptionPlayer  `json:"-"`                             // Names are used to build the picker, not persisted in the ticket JSON.
	CompanyChoices    []receptionCompany `json:"-"`                             // Company details are used to build the picker, not saved in the ticket JSON.
	NextCompanyCursor string             `json:"next_company_cursor,omitempty"` // Saved cursor for the next company page.
}

// receptionPlayer contains the profile fields required to identify the applicant and reported citizenship.
type receptionPlayer struct {
	ID       string `json:"_id"`
	Username string `json:"username"`
	Country  string `json:"country"`
}

// receptionCompany contains the company name and owner used for the rename challenge.
type receptionCompany struct {
	ID    string `json:"_id"`
	Name  string `json:"name"`
	Owner string `json:"user"`
}

// Accept a War Era ID or its official player/company profile URL.
func receptionWarEraID(input, entity string) (string, error) {
	id := strings.TrimSpace(input)
	if strings.Contains(id, "://") {
		link, err := url.Parse(id)
		if err != nil || link.Scheme != "https" ||
			link.Host != "app.warera.io" || link.User != nil {
			return "", fmt.Errorf("use an https://app.warera.io profile link")
		}
		parts := strings.Split(strings.Trim(link.Path, "/"), "/")
		if len(parts) != 2 || parts[0] != entity {
			return "", fmt.Errorf("enter a War Era %s profile link", entity)
		}
		id = parts[1]
	}

	// Normalize raw IDs and require exactly 24 hexadecimal characters.
	id = strings.ToLower(id)
	if _, err := hex.DecodeString(id); len(id) != 24 || err != nil {
		return "", fmt.Errorf("the %s ID must contain 24 hexadecimal characters", entity)
	}
	return id, nil
}

// getReceptionPlayer loads a profile through the shared client and requires identity and citizenship fields.
func (api *warEraClient) getReceptionPlayer(
	ctx context.Context, id string,
) (receptionPlayer, error) {
	var player receptionPlayer
	err := api.get(ctx, "user.getUserLite", map[string]string{
		"userId": id,
	}, &player)
	if err != nil {
		log.Printf("Reception player lookup failed: %v", err)
		return player, fmt.Errorf("War Era couldn't load that player; check the link and try again")
	}
	if player.ID != id || player.Username == "" || player.Country == "" {
		return player, fmt.Errorf("War Era returned incomplete player details")
	}
	return player, nil
}

// getReceptionCompany loads the submitted company and requires its ID and owner.
func (api *warEraClient) getReceptionCompany(
	ctx context.Context, id string,
) (receptionCompany, error) {
	var company receptionCompany
	err := api.get(ctx, "company.getById", map[string]string{
		"companyId": id,
	}, &company)
	if err != nil {
		log.Printf("Reception company lookup failed: %v", err)
		return company, fmt.Errorf("War Era couldn't load that company; check the link and try again")
	}
	if company.ID != id || company.Owner == "" {
		return company, fmt.Errorf("War Era returned incomplete company details")
	}
	return company, nil
}

// receptionVerificationModal asks only for the applicant's username or player profile link.
func receptionVerificationModal(ownerID string) *discordgo.InteractionResponse {
	return &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseModal,
		Data: &discordgo.InteractionResponseData{
			CustomID: receptionVerificationPrefix + "form:" + ownerID,
			Title:    "Find your War Era account",
			Components: []discordgo.MessageComponent{
				discordgo.ActionsRow{
					Components: []discordgo.MessageComponent{
						discordgo.TextInput{
							CustomID:    "player",
							Label:       "War Era username or profile link",
							Style:       discordgo.TextInputShort,
							Placeholder: "Abaddon or https://app.warera.io/user/...",
							Required:    true,
							MaxLength:   200,
						},
					},
				},
			},
		},
	}
}

// handleVerification routes verification buttons and form submissions after the shared member/server guard.
// It returns true when the interaction belongs to verification, including rejected or malformed requests.
func (r *receptionService) handleVerification(
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
) bool {
	var customID string
	switch event.Type {
	// Accept buttons only from messages authored by this bot.
	case discordgo.InteractionMessageComponent:
		if event.Message == nil || event.Message.Author == nil ||
			event.Message.Author.ID != s.State.User.ID {
			return false
		}
		customID = event.MessageComponentData().CustomID
	case discordgo.InteractionModalSubmit:
		customID = event.ModalSubmitData().CustomID
	default:
		return false
	}

	// Ignore unrelated components and validate the applicant ID encoded in this interaction.
	payload, matched := strings.CutPrefix(customID, receptionVerificationPrefix)
	if !matched {
		return false
	}
	parts := strings.Split(payload, ":")
	if len(parts) < 2 || !validReceptionDiscordID(parts[1]) {
		return true
	}
	action, ownerID := parts[0], parts[1]

	// Only the applicant named in the custom ID may submit or complete this verification.
	if event.Member.User.ID != ownerID {
		if err := s.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{
				Content: "Only the applicant can link their War Era account.",
				Flags:   discordgo.MessageFlagsEphemeral,
			},
		}); err != nil {
			log.Printf("Could not refuse account verification: %v", err)
		}
		return true
	}

	// Opening a modal must be the initial response, before any deferred acknowledgement.
	if action == "start" && event.Type == discordgo.InteractionMessageComponent {
		if err := s.InteractionRespond(
			event.Interaction, receptionVerificationModal(ownerID),
		); err != nil {
			log.Printf("Could not open verification form: %v", err)
		}
		return true
	}

	// Accept form submissions and the supported verification buttons or picker actions.
	isForm := action == "form" &&
		event.Type == discordgo.InteractionModalSubmit

	isComponent := event.Type == discordgo.InteractionMessageComponent &&
		slices.Contains([]string{
			"complete", "select", "company", "companies-next",
			"method-company", "method-donation", "donation-complete",
		}, action)

	if !isForm && !isComponent {
		return true
	}

	// Share verification replies in the ticket channel; owner checks still restrict buttons and pickers.
	if err := s.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
	}); err != nil {
		log.Printf("Could not acknowledge account verification: %v", err)
		return true
	}

	// Bound verification and its reply with a forty-five-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	reply, verification, err := r.verifyTicketAccount(ctx, s, event, action, ownerID, parts)
	if err != nil {
		log.Printf("Reception verification failed: %v", err)
		reply = "Verification couldn't finish. " + err.Error()
	}

	// Build the challenge, player picker, or company picker from the saved verification state.
	components := []discordgo.MessageComponent{}
	if err == nil {
		components = receptionVerificationComponents(ownerID, verification)
	}

	// Replace the shared acknowledgement and suppress mentions in submitted profile text.
	if _, err := s.InteractionResponseEdit(event.Interaction, &discordgo.WebhookEdit{
		Content:         &reply,
		Components:      &components,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}, discordgo.WithContext(ctx)); err != nil {
		log.Printf("Could not edit account verification reply: %v", err)
	}
	return true
}

// verifyTicketAccount validates the current open ticket, advances verification, and persists its progress.
func (r *receptionService) verifyTicketAccount(
	ctx context.Context,
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
	action, ownerID string,
	parts []string,
) (string, *receptionVerification, error) {
	if r.store == nil || r.api == nil {
		return "", nil, fmt.Errorf("reception verification requires Appwrite and War Era")
	}

	// Share the applicant lock with ticket opening and controls so local operations cannot overlap.
	value, _ := r.locks.LoadOrStore(ownerID, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	if err := ctx.Err(); err != nil {
		return "", nil, err
	}

	rowID := feedRowID("reception-ticket", r.guildID, ownerID)
	ticket, err := r.store.loadReceptionTicket(ctx, rowID)
	if err != nil {
		return "", nil, fmt.Errorf("the saved ticket couldn't be loaded; contact staff")
	}
	// Reject submissions for another owner, server, channel, or a ticket that is no longer open.
	if ticket.GuildID != r.guildID || ticket.OwnerID != ownerID ||
		ticket.ChannelID != event.ChannelID || ticket.Status != "open" {
		return "", nil, fmt.Errorf("verification requires your current open ticket")
	}

	// Upgrade previously verified tickets to independent account links.
	if ticket.Verification != nil && ticket.Verification.State == "verified" {
		if err := r.store.recordReceptionAccountLink(ctx, ticket); err != nil {
			return "", nil, err
		}
	}

	// Reuse an established link only after validating this applicant's current open ticket.
	link, err := r.store.loadReceptionAccountLink(ctx, r.guildID, ownerID)
	if err != nil {
		return "", nil, fmt.Errorf("saved account link couldn't be checked: %w", err)
	}
	if link != nil {
		// Citizenship and username are refreshed from War Era for the current visit.
		player, err := r.api.getReceptionPlayer(ctx, link.PlayerID)
		if err != nil {
			return "", nil, err
		}

		ticket.Verification = &receptionVerification{
			PlayerID:   player.ID,
			Username:   player.Username,
			CountryID:  player.Country,
			State:      "verified",
			VerifiedAt: link.VerifiedAt,
		}
		// Check admission against the restored account's freshly loaded citizenship before saving.
		r.checkReceptionEligibility(ctx, &ticket)
		// Attempt automatic embassy admission only when the checked account qualifies.
		r.processReceptionEmbassy(ctx, s, &ticket)

		// Attach the saved ownership proof to this ticket before reporting restoration.
		if err := r.store.saveReceptionTicket(ctx, rowID, ticket); err != nil {
			return "", nil, fmt.Errorf("linked account couldn't be attached to this ticket")
		}
		if err := r.ensureTicketControls(ctx, s, rowID, &ticket); err != nil {
			log.Printf("Account link restored but ticket card refresh failed: %v", err)
		}

		reply := "Your saved account link was restored for " +
			displayRegisteredUnitName(player.Username) + ".\n\n" +
			receptionEligibilityText(ticket.Verification)

		return reply, nil, nil
	}

	// Route form input, player/company selections, pagination, or challenge completion.
	if action == "form" {
		inputs := make(map[string]string)
		for _, component := range event.ModalSubmitData().Components {
			row, ok := component.(*discordgo.ActionsRow)
			if !ok {
				continue
			}
			for _, component := range row.Components {
				input, ok := component.(*discordgo.TextInput)
				if ok {
					inputs[input.CustomID] = input.Value
				}
			}
		}
		if err := r.beginTicketVerification(ctx, &ticket, inputs); err != nil {
			return "", nil, err
		}
	} else if action == "select" {
		// Validate the saved picker and continue with the selected player ID.
		if err := r.selectTicketPlayer(ctx, &ticket, event, parts); err != nil {
			return "", nil, err
		}
	} else if action == "method-company" {
		// Validate the method picker before fetching the selected player's companies.
		selection, err := receptionPendingSelection(
			&ticket, parts, "select-method",
		)
		if err != nil {
			return "", nil, err
		}
		player, err := r.api.getReceptionPlayer(ctx, selection.PlayerID)
		if err != nil {
			return "", nil, err
		}
		if err := r.loadTicketCompanyPage(
			ctx, &ticket, player, "",
		); err != nil {
			return "", nil, err
		}
	} else if action == "method-donation" {
		// Prepare or reuse the saved donation challenge after checking its current settings.
		if err := r.startTicketDonation(ctx, &ticket, parts); err != nil {
			return "", nil, err
		}
	} else if action == "donation-complete" {
		// Confirm the donation proof and record the independent account link.
		if err := r.completeTicketDonation(ctx, &ticket, parts); err != nil {
			return "", nil, err
		}
	} else if action == "company" {
		// Validate the chosen company and start its ownership challenge.
		if err := r.selectTicketCompany(ctx, &ticket, event, parts); err != nil {
			return "", nil, err
		}
	} else if action == "companies-next" {
		// Require the current company picker before advancing its saved cursor.
		selection, err := receptionPendingSelection(&ticket, parts, "select-company")
		if err != nil {
			return "", nil, err
		}
		if selection.NextCompanyCursor == "" {
			return "", nil, fmt.Errorf("there are no more company pages")
		}
		player := receptionPlayer{
			ID:       selection.PlayerID,
			Username: selection.Username,
			Country:  selection.CountryID,
		}
		if err := r.loadTicketCompanyPage(
			ctx, &ticket, player, selection.NextCompanyCursor,
		); err != nil {
			return "", nil, err
		}
	} else {
		if err := r.completeTicketVerification(ctx, &ticket, parts); err != nil {
			return "", nil, err
		}
	}

	// Check admission only when ownership is verified; picker and challenge states are skipped.
	r.checkReceptionEligibility(ctx, &ticket)
	// Attempt automatic embassy admission only when the checked account qualifies.
	r.processReceptionEmbassy(ctx, s, &ticket)

	// Save progress before showing a challenge or reporting completion to the applicant.
	if err := r.store.saveReceptionTicket(ctx, rowID, ticket); err != nil {
		return "", nil, fmt.Errorf("verification progress couldn't be saved; please retry")
	}
	if err := r.ensureTicketControls(ctx, s, rowID, &ticket); err != nil {
		log.Printf("Verification saved but reception card refresh failed: %v", err)
	}

	// Explain the saved review state or give the applicant the exact company-rename challenge.
	verification := ticket.Verification
	switch verification.State {
	case "select-method":
		return "**Account selected · " +
				displayRegisteredUnitName(verification.Username) +
				"**\nChoose how to prove this account belongs to you.",
			verification, nil

	case "donation-challenge":
		return receptionDonationText(verification), verification, nil

	case "select-player":
		return "Select your War Era player below. Each entry includes its player ID so you can distinguish similar names.", verification, nil
	case "select-company":
		return fmt.Sprintf(
			"**Account selected · %s**\nChoose one of your companies below. "+
				"Deep State will generate a temporary name for it.",
			displayRegisteredUnitName(verification.Username),
		), verification, nil
	case "citizen-review":
		return "Your profile reports Kenyan citizenship. Reception staff will handle your application here.", nil, nil
	case "manual-review":
		return "No owned company was found. Use Link War Era account again " +
				"to choose donation verification if enabled, or ask staff for help.",
			nil, nil
	case "verified":
		// Donation proof has no company-name restoration step.
		if verification.Method == "donation" {
			return "Your War Era account ownership is verified through your donation.\n\n" +
				receptionEligibilityText(verification), nil, nil
		}
		// Include the saved admission result alongside successful ownership verification.
		return "Your War Era account ownership is verified. You can restore your company's original name.\n\n" +
			receptionEligibilityText(verification), nil, nil
	default:
		// Link the selected company and show the exact temporary name and challenge deadline.
		return fmt.Sprintf(
			"**Prove ownership of %s**\n\n"+
				"Rename [your selected company](https://app.warera.io/company/%s) to exactly:\n"+
				"`%s`\n\nThen press **Verify**. After success, you can restore its original name.\n"+
				"Expires <t:%d:R>.",
			displayRegisteredUnitName(verification.Username),
			verification.CompanyID,
			verification.Code,
			verification.ExpiresAt.Unix(),
		), verification, nil
	}
}

// beginTicketVerification resolves a player profile or starts a username search, then prepares verification methods.
func (r *receptionService) beginTicketVerification(
	ctx context.Context,
	ticket *receptionTicket,
	inputs map[string]string,
) error {
	playerID, err := receptionWarEraID(inputs["player"], "user")
	if err != nil {
		// Reject malformed profile URLs; other non-ID input can be searched as a username.
		if strings.Contains(strings.TrimSpace(inputs["player"]), "://") {
			return err
		}
		return r.searchTicketPlayers(ctx, ticket, inputs)
	}

	// Fetch the selected player before preparing the available ownership-verification methods.
	player, err := r.api.getReceptionPlayer(ctx, playerID)
	if err != nil {
		return err
	}
	// Offer enabled methods, retaining the company flow when donation is disabled.
	return r.prepareVerificationMethods(ctx, ticket, player)
}

// completeTicketVerification confirms the current challenge through fresh company and player lookups.
func (r *receptionService) completeTicketVerification(
	ctx context.Context,
	ticket *receptionTicket,
	parts []string,
) error {
	verification := ticket.Verification
	// Reject replaced or stale buttons before using their challenge.
	if verification == nil || verification.State != "challenge" ||
		len(parts) != 3 || parts[2] != verification.Code {
		return fmt.Errorf("this challenge was replaced; use Link War Era account again")
	}
	if !time.Now().Before(verification.ExpiresAt) {
		return fmt.Errorf("this challenge expired; use Link War Era account again")
	}

	// Recheck company ownership and require its current name to match the saved code exactly.
	company, err := r.api.getReceptionCompany(ctx, verification.CompanyID)
	if err != nil {
		return err
	}
	if company.Owner != verification.PlayerID {
		return fmt.Errorf("company ownership changed; submit your profile again")
	}
	if company.Name != verification.Code {
		return fmt.Errorf("the company name doesn't match the code yet; rename it exactly and retry")
	}

	// Refresh player details and check expiry again after the network requests finish.
	player, err := r.api.getReceptionPlayer(ctx, verification.PlayerID)
	if err != nil {
		return err
	}
	if !time.Now().Before(verification.ExpiresAt) {
		return fmt.Errorf("the challenge expired during the check; start again")
	}

	// Record successful ownership verification and clear the challenge code and expiry.
	verification.Username = player.Username
	verification.CountryID = player.Country
	verification.State = "verified"
	verification.VerifiedAt = time.Now().UTC()
	verification.Code = ""
	verification.ExpiresAt = time.Time{}

	// Confirm the independent account link before the caller saves this ticket as verified.
	return r.store.recordReceptionAccountLink(ctx, *ticket)
}

// receptionVerificationField builds the ticket card summary, including expired-challenge guidance.
func receptionVerificationField(ticket *receptionTicket) *discordgo.MessageEmbedField {
	value := "Use **Link War Era account** below to submit your profile."
	if verification := ticket.Verification; verification != nil {
		name := displayRegisteredUnitName(verification.Username)
		switch verification.State {
		case "select-method":
			value = name + " · Awaiting verification method selection."

		case "donation-challenge":
			// Expired challenges direct applicants to staff if they already donated.
			value = name + " · Donation ownership check pending."
			if !time.Now().Before(verification.ExpiresAt) {
				value = name +
					" · Donation challenge expired. Contact staff if already paid."
			}
		case "select-player":
			value = "Player search completed · Awaiting applicant selection."
		case "select-company":
			value = name + " · Awaiting company selection."
		case "citizen-review":
			value = name + " · Kenyan applicant awaiting staff review."
		case "manual-review":
			value = name + " · Ownership verification requires staff assistance."
		case "challenge":
			value = name + " · Ownership check pending."
			if !time.Now().Before(verification.ExpiresAt) {
				value = name + " · Challenge expired. Submit the form again."
			}
		case "verified":
			value = name + " · Account ownership verified."
		}
	}
	return &discordgo.MessageEmbedField{
		Name:  "War Era account",
		Value: value,
	}
}

// searchTicketPlayers prepares a short-lived picker from a username search.
func (r *receptionService) searchTicketPlayers(
	ctx context.Context,
	ticket *receptionTicket,
	inputs map[string]string,
) error {
	// Measure characters rather than bytes when validating the trimmed search text.
	query := strings.TrimSpace(inputs["player"])
	if length := len([]rune(query)); length < 2 || length > 50 {
		return fmt.Errorf("enter a username between 2 and 50 characters, or paste the profile link")
	}

	var result struct {
		UserIDs []string `json:"userIds"`
	}
	if err := r.api.get(ctx, "search.searchAnything", map[string]string{
		"searchText": query,
	}, &result); err != nil {
		log.Printf("Reception player search failed: %v", err)
		return fmt.Errorf("War Era search is unavailable; please retry")
	}

	// Deduplicate results while retaining their search order.
	ids := make([]string, 0, len(result.UserIDs))
	for _, id := range result.UserIDs {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return fmt.Errorf("no players matched that name; try another spelling or paste your profile link")
	}
	// Ask for a narrower search instead of fetching or showing more than ten candidates.
	if len(ids) > 10 {
		return fmt.Errorf("too many players matched; enter a more specific name or paste your profile link")
	}

	players := make([]receptionPlayer, len(ids))
	failures := make([]error, len(ids))
	workerCount := min(4, len(ids))

	// Up to four workers fetch separate indexes, preserving the result order without overlapping writes.
	var workers sync.WaitGroup
	for worker := range workerCount {
		workers.Add(1)
		go func(offset int) {
			defer workers.Done()
			for i := offset; i < len(ids); i += workerCount {
				players[i], failures[i] = r.api.getReceptionPlayer(ctx, ids[i])
			}
		}(worker)
	}
	workers.Wait()

	// Require every candidate profile before replacing the ticket's verification state.
	for _, err := range failures {
		if err != nil {
			return fmt.Errorf("some matching profiles couldn't be loaded; retry or paste your profile link")
		}
	}

	// Give this picker a fresh token so a later search can invalidate its selections.
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return fmt.Errorf("the player picker couldn't be prepared; please retry")
	}

	ticket.Verification = &receptionVerification{
		State:        "select-player",
		CandidateIDs: ids,
		Candidates:   players,
		Code:         "SEL-" + hex.EncodeToString(random),
		ExpiresAt:    time.Now().UTC().Add(30 * time.Minute),
	}
	return nil
}

// selectTicketPlayer validates the current player picker and continues with the selected profile.
func (r *receptionService) selectTicketPlayer(
	ctx context.Context,
	ticket *receptionTicket,
	event *discordgo.InteractionCreate,
	parts []string,
) error {
	// Reuse the pending-selection checks for the saved state, token, and expiry.
	selection, err := receptionPendingSelection(ticket, parts, "select-player")
	if err != nil {
		return err
	}

	// Accept exactly one player ID from the saved search results.
	values := event.MessageComponentData().Values
	if len(values) != 1 || !slices.Contains(selection.CandidateIDs, values[0]) {
		return fmt.Errorf("choose a player from your current search results")
	}

	// Resolve the selected profile through the same flow used for a directly submitted ID.
	return r.beginTicketVerification(ctx, ticket, map[string]string{
		"player": values[0],
	})
}
