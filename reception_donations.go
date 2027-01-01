package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// receptionDonationChallenge records a time-limited in-game donation request and any confirmed transaction proof.
type receptionDonationChallenge struct {
	GuildID       string    `json:"guild_id"`
	OwnerID       string    `json:"owner_id"`
	PlayerID      string    `json:"player_id"`
	CountryID     string    `json:"country_id"`
	CountryName   string    `json:"country_name"`
	Code          string    `json:"code"`
	Cents         int64     `json:"cents"`
	IssuedAt      time.Time `json:"issued_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	TransactionID string    `json:"transaction_id,omitempty"`
	TransactionAt time.Time `json:"transaction_at,omitempty"`
	VerifiedAt    time.Time `json:"verified_at,omitempty"`
}

// receptionDonationTransaction maps the transaction fields used to verify the donor, recipient, amount, and time.
type receptionDonationTransaction struct {
	ID        string      `json:"_id"`
	Money     json.Number `json:"money"`
	BuyerID   string      `json:"buyerId"`
	CountryID string      `json:"sellerCountryId"`
	SellerID  string      `json:"sellerId"`
	ItemCode  string      `json:"itemCode"`
	Type      string      `json:"transactionType"`
	CreatedAt time.Time   `json:"createdAt"`
}

// Compare exact decimal amounts without floating-point rounding.
func donationCents(number json.Number) (int64, bool) {
	s := number.String()
	if len(s) == 0 || len(s) > 32 {
		return 0, false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && c != '.' {
			return 0, false
		}
	}
	// Convert to exact cents and reject amounts with fractional cents or values outside int64.
	amount, ok := new(big.Rat).SetString(s)
	if !ok || amount.Sign() <= 0 {
		return 0, false
	}
	amount.Mul(amount, big.NewRat(100, 1))
	if !amount.IsInt() || !amount.Num().IsInt64() {
		return 0, false
	}
	return amount.Num().Int64(), true
}

// donationMatches accepts only an exact in-game country donation within this challenge's time window.
func donationMatches(
	tx receptionDonationTransaction,
	challenge receptionDonationChallenge,
) bool {
	cents, ok := donationCents(tx.Money)
	return ok &&
		challenge.Cents >= 101 && challenge.Cents <= 199 &&
		!challenge.IssuedAt.IsZero() &&
		challenge.ExpiresAt.After(challenge.IssuedAt) &&
		tx.ID != "" &&
		tx.Type == "donation" &&
		tx.BuyerID == challenge.PlayerID &&
		tx.CountryID == challenge.CountryID &&
		tx.SellerID == "" &&
		tx.ItemCode == "" &&
		cents == challenge.Cents &&
		tx.CreatedAt.After(challenge.IssuedAt) &&
		!tx.CreatedAt.After(challenge.ExpiresAt)
}

// sameDonationChallenge compares the saved challenge identity independently of its later proof fields.
func sameDonationChallenge(a, b receptionDonationChallenge) bool {
	return a.Code != "" &&
		a.GuildID == b.GuildID &&
		a.OwnerID == b.OwnerID &&
		a.PlayerID == b.PlayerID &&
		a.CountryID == b.CountryID &&
		a.Code == b.Code &&
		a.Cents == b.Cents &&
		a.IssuedAt.Equal(b.IssuedAt) &&
		a.ExpiresAt.Equal(b.ExpiresAt)
}

// donationAmount formats whole cents as an amount with exactly two decimal places.
func donationAmount(cents int64) string {
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}

// findReceptionDonation searches at most three transaction pages and rejects repeated cursors.
func (api *warEraClient) findReceptionDonation(
	ctx context.Context,
	challenge receptionDonationChallenge,
) (*receptionDonationTransaction, error) {
	cursor := ""
	seen := map[string]bool{}

	for range 3 {
		input := map[string]any{
			"userId":          challenge.PlayerID,
			"transactionType": "donation",
			"limit":           100,
		}
		if cursor != "" {
			input["cursor"] = cursor
		}

		var page struct {
			Items      []receptionDonationTransaction `json:"items"`
			NextCursor string                         `json:"nextCursor"`
		}
		if err := api.get(
			ctx, "transaction.getPaginatedTransactions", input, &page,
		); err != nil {
			return nil, err
		}
		// A missing list is an error; a complete empty page may simply have no matching donation.
		if page.Items == nil {
			return nil, fmt.Errorf("War Era returned an incomplete donation list")
		}
		for _, tx := range page.Items {
			if donationMatches(tx, challenge) {
				return &tx, nil
			}
		}
		if page.NextCursor == "" {
			return nil, nil
		}
		if page.NextCursor == cursor || seen[page.NextCursor] {
			return nil, fmt.Errorf("War Era repeated a donation cursor; retry later")
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
	return nil, fmt.Errorf(
		"too many donation pages to check safely; ask staff before donating again",
	)
}

// Avoid requesting a donation for a player who already has a verified link.
func (a *appwriteArtwork) receptionPlayerLinked(
	ctx context.Context, guildID, playerID string,
) (bool, error) {
	query := url.Values{}
	for _, q := range []map[string]any{
		{
			"method":    "equal",
			"attribute": "guild_id",
			"values":    []string{guildID},
		},
		{
			"method":    "equal",
			"attribute": "player_id",
			"values":    []string{playerID},
		},
		{"method": "limit", "values": []int{1}},
	} {
		encoded, err := json.Marshal(q)
		if err != nil {
			return false, err
		}
		query.Add("queries[]", string(encoded))
	}

	req, err := http.NewRequestWithContext(
		ctx, http.MethodGet,
		a.accountLinksRowsURL+"?"+query.Encode(), nil,
	)
	if err != nil {
		return false, err
	}
	req.Header.Set("X-Appwrite-Project", a.projectID)
	req.Header.Set("X-Appwrite-Key", a.apiKey)

	res, err := a.client.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return false, fmt.Errorf(
			"check existing player link: HTTP %d", res.StatusCode,
		)
	}

	var page struct {
		Rows []receptionAccountLink `json:"rows"`
	}
	if err := json.NewDecoder(
		io.LimitReader(res.Body, 64<<10),
	).Decode(&page); err != nil {
		return false, err
	}
	if page.Rows == nil {
		return false, fmt.Errorf(
			"account-link lookup returned an incomplete response",
		)
	}
	for _, link := range page.Rows {
		if link.GuildID != guildID ||
			link.PlayerID != playerID ||
			link.DiscordID == "" ||
			link.VerifiedAt.IsZero() {
			return false, fmt.Errorf(
				"account-link lookup returned mismatched or incomplete details",
			)
		}
	}
	return len(page.Rows) > 0, nil
}

// startTicketDonation reuses an active challenge or saves a new one before asking the applicant to donate.
func (r *receptionService) startTicketDonation(
	ctx context.Context, ticket *receptionTicket, parts []string,
) error {
	selection, err := receptionPendingSelection(ticket, parts, "select-method")
	if err != nil {
		return err
	}
	settings, err := r.store.loadReceptionSettings(ctx, r.guildID)
	if err != nil {
		return err
	}
	if !settings.DonationVerificationEnabled {
		return fmt.Errorf(
			"donation verification is not enabled; choose company verification",
		)
	}
	player, err := r.api.getReceptionPlayer(ctx, selection.PlayerID)
	if err != nil {
		return err
	}

	// Serialize local challenge creation for the same War Era player across applicant tickets.
	value, _ := r.locks.LoadOrStore("donation:"+player.ID, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	// An established ownership link avoids asking for another in-game donation.
	linked, err := r.store.receptionPlayerLinked(ctx, r.guildID, player.ID)
	if err != nil {
		return err
	}
	if linked {
		return fmt.Errorf(
			"this player already has a verified Discord link; submit the profile again or contact staff",
		)
	}

	countries, err := r.api.getCountries(ctx)
	if err != nil {
		return err
	}
	countryName := ""
	for _, country := range countries {
		if country.ID == player.Country {
			countryName = country.Name
			break
		}
	}
	if countryName == "" {
		return fmt.Errorf("the player's country couldn't be resolved")
	}

	rowID := feedRowID("donation-challenge", r.guildID, player.ID)
	var challenge receptionDonationChallenge
	found, err := r.store.readEmbassyState(ctx, rowID, &challenge)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	// Preserve active challenges and successful proofs, rejecting claims by another applicant.
	if found {
		if challenge.GuildID != r.guildID || challenge.PlayerID != player.ID {
			return fmt.Errorf("saved donation challenge has mismatched details")
		}
		active := now.Before(challenge.ExpiresAt) ||
			!challenge.VerifiedAt.IsZero()

		if active && challenge.OwnerID != ticket.OwnerID {
			return fmt.Errorf(
				"this player already has a donation challenge or ownership proof; use company verification or contact staff",
			)
		}
		if active && (!challenge.VerifiedAt.IsZero() ||
			challenge.CountryID == player.Country) {
			if challenge.Code == "" ||
				challenge.Cents < 101 || challenge.Cents > 199 {
				return fmt.Errorf("saved donation challenge needs staff review")
			}
			ticket.Verification = donationVerification(player, challenge)
			return nil
		}
	}

	code, err := receptionRandomCode("DON-")
	if err != nil {
		return err
	}
	// Choose an exact amount from 101 through 199 cents using the secure random source.
	randomAmount, err := rand.Int(rand.Reader, big.NewInt(99))
	if err != nil {
		return fmt.Errorf("couldn't prepare a donation amount; retry")
	}

	challenge = receptionDonationChallenge{
		GuildID:     r.guildID,
		OwnerID:     ticket.OwnerID,
		PlayerID:    player.ID,
		CountryID:   player.Country,
		CountryName: countryName,
		Code:        code,
		Cents:       101 + randomAmount.Int64(),
		IssuedAt:    now,
		ExpiresAt:   now.Add(30 * time.Minute),
	}

	// Reserve a new row with create-only semantics, or update the previously loaded challenge.
	written, err := r.store.writeEmbassyState(
		ctx, rowID, challenge, !found,
	)
	if err != nil {
		return err
	}
	if !written {
		return fmt.Errorf(
			"another request prepared this challenge; retry without donating yet",
		)
	}

	ticket.Verification = donationVerification(player, challenge)
	return nil
}

// donationVerification builds the ticket display state from the saved player-specific challenge.
func donationVerification(
	player receptionPlayer, challenge receptionDonationChallenge,
) *receptionVerification {
	return &receptionVerification{
		PlayerID:  player.ID,
		Username:  player.Username,
		CountryID: challenge.CountryID,
		State:     "donation-challenge",
		Method:    "donation",
		Code:      challenge.Code,
		ExpiresAt: challenge.ExpiresAt,
		Donation:  &challenge,
	}
}

// A transaction can complete only one challenge. Identical retries are allowed.
func (r *receptionService) claimDonationProof(
	ctx context.Context, proof receptionDonationChallenge,
) (receptionDonationChallenge, error) {
	// A global transaction key prevents the same proof from being claimed by another challenge or server.
	rowID := feedRowID("donation-proof", "global", proof.TransactionID)
	created, err := r.store.writeEmbassyState(ctx, rowID, proof, true)
	if err != nil {
		return proof, err
	}
	if created {
		return proof, nil
	}

	var existing receptionDonationChallenge
	found, err := r.store.readEmbassyState(ctx, rowID, &existing)
	if err != nil {
		return proof, err
	}
	if !found ||
		!sameDonationChallenge(existing, proof) ||
		existing.TransactionID != proof.TransactionID ||
		existing.VerifiedAt.IsZero() {
		return proof, fmt.Errorf(
			"that transaction was already claimed for another verification; contact staff",
		)
	}
	return existing, nil
}

// completeTicketDonation validates the saved challenge, claims a matching transaction, and records the account link.
func (r *receptionService) completeTicketDonation(
	ctx context.Context, ticket *receptionTicket, parts []string,
) error {
	v := ticket.Verification
	if v == nil || v.State != "donation-challenge" ||
		v.Donation == nil || len(parts) != 3 || parts[2] != v.Code {
		return fmt.Errorf(
			"this donation challenge was replaced; use Link War Era account again",
		)
	}

	settings, err := r.store.loadReceptionSettings(ctx, r.guildID)
	if err != nil {
		return err
	}
	if !settings.DonationVerificationEnabled {
		return fmt.Errorf(
			"donation verification is currently disabled; ask staff",
		)
	}

	// Share the player lock with challenge creation while checking and saving proof.
	value, _ := r.locks.LoadOrStore("donation:"+v.PlayerID, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	rowID := feedRowID("donation-challenge", r.guildID, v.PlayerID)
	var challenge receptionDonationChallenge
	found, err := r.store.readEmbassyState(ctx, rowID, &challenge)
	if err != nil {
		return err
	}
	// Require the current saved challenge to match the ticket, owner, player, and button token.
	if !found ||
		!sameDonationChallenge(challenge, *v.Donation) ||
		challenge.GuildID != ticket.GuildID ||
		challenge.OwnerID != ticket.OwnerID ||
		challenge.PlayerID != v.PlayerID ||
		challenge.Code != v.Code {
		return fmt.Errorf(
			"this donation challenge is no longer current; start again",
		)
	}

	player, err := r.api.getReceptionPlayer(ctx, v.PlayerID)
	if err != nil {
		return err
	}

	// Fresh proofs require unchanged citizenship and a transaction found before challenge expiry.
	if challenge.VerifiedAt.IsZero() {
		if !time.Now().Before(challenge.ExpiresAt) {
			return fmt.Errorf(
				"this challenge expired; if you already donated, contact staff before starting another donation",
			)
		}
		if player.Country != challenge.CountryID {
			return fmt.Errorf(
				"citizenship changed; start a new challenge for your current country",
			)
		}

		tx, err := r.api.findReceptionDonation(ctx, challenge)
		if err != nil {
			return err
		}
		if tx == nil {
			return fmt.Errorf(
				"no matching donation was found yet; donate only once, then retry Verify shortly",
			)
		}
		if !time.Now().Before(challenge.ExpiresAt) {
			return fmt.Errorf(
				"the challenge expired during the check; ask staff if you donated",
			)
		}

		challenge.TransactionID = tx.ID
		challenge.TransactionAt = tx.CreatedAt
		challenge.VerifiedAt = time.Now().UTC()

		// Claim the transaction before saving progress so retries cannot repurpose the same donation.
		challenge, err = r.claimDonationProof(ctx, challenge)
		if err != nil {
			return err
		}
		if _, err := r.store.writeEmbassyState(
			ctx, rowID, challenge, false,
		); err != nil {
			return fmt.Errorf(
				"donation proof claimed but progress save failed; retry Verify: %w",
				err,
			)
		}
	} else if challenge.TransactionID == "" {
		return fmt.Errorf("saved donation proof is incomplete; contact staff")
	}

	// A saved successful proof can finish linking after a storage failure.
	v.PlayerID = player.ID
	v.Username = player.Username
	v.CountryID = player.Country
	v.State = "verified"
	v.Method = "donation"
	v.VerifiedAt = challenge.VerifiedAt
	v.Code = ""
	v.ExpiresAt = time.Time{}
	v.Donation = &challenge

	return r.store.recordReceptionAccountLink(ctx, *ticket)
}

// receptionDonationText explains the exact in-game amount, destination, deadline, and safe retry behavior.
func receptionDonationText(v *receptionVerification) string {
	if v.Donation == nil {
		return "Start from Link War Era account again."
	}
	d := v.Donation
	if !d.VerifiedAt.IsZero() {
		return "Your donation was confirmed. Press Verify to finish saving your account link."
	}
	return fmt.Sprintf(
		"**Prove ownership of %s**\n"+
			"Donate exactly **%s** in-game money from this player to **%s** "+
			"using the country's donation option.\n\n"+
			"Make the donation once, then press **Verify donation** before <t:%d:f>. "+
			"You can retry Verify while it is pending.\n"+
			"Older donations and transfers to other recipients will not match.",
		displayRegisteredUnitName(v.Username),
		donationAmount(d.Cents),
		displayRegisteredUnitName(d.CountryName),
		d.ExpiresAt.Unix(),
	)
}

// prepareVerificationMethods offers a method picker only when donation verification is enabled.
func (r *receptionService) prepareVerificationMethods(
	ctx context.Context, ticket *receptionTicket, player receptionPlayer,
) error {
	settings, err := r.store.loadReceptionSettings(ctx, r.guildID)
	if err != nil {
		return err
	}
	// Preserve the existing company flow when the new option is disabled.
	if !settings.DonationVerificationEnabled {
		return r.loadTicketCompanyPage(ctx, ticket, player, "")
	}

	// Bind the method choice to a fresh thirty-minute token and the selected player.
	code, err := receptionRandomCode("METHOD-")
	if err != nil {
		return err
	}
	ticket.Verification = &receptionVerification{
		PlayerID:        player.ID,
		Username:        player.Username,
		CountryID:       player.Country,
		State:           "select-method",
		Code:            code,
		ExpiresAt:       time.Now().UTC().Add(30 * time.Minute),
		DonationEnabled: true,
	}
	return nil
}
