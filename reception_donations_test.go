package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Verify decimal amounts convert to exact cents without accepting rounding, signs, exponents, or invalid formats.
func TestDonationExactMoney(t *testing.T) {
	for input, want := range map[string]int64{
		"1.39": 139, "1.39000": 139, "5": 500, "1.01": 101,
	} {
		got, ok := donationCents(json.Number(input))
		if !ok || got != want {
			t.Errorf("%s: got %d, %v", input, got, ok)
		}
	}
	for _, input := range []string{
		"", "0", "-1.39", "1.389999", "1e0", "NaN", "1/2",
	} {
		if _, ok := donationCents(json.Number(input)); ok {
			t.Errorf("accepted %q", input)
		}
	}
}

// donationTestChallenge provides fixed identities, amount, and timestamps for deterministic tests.
func donationTestChallenge() receptionDonationChallenge {
	issued := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	return receptionDonationChallenge{
		GuildID:   "guild",
		OwnerID:   "discord-user",
		PlayerID:  "6970c2db92bf184237014e10",
		CountryID: "6873d0ea1758b40e712b5ef3",
		Code:      "DON-example",
		Cents:     139,
		IssuedAt:  issued,
		ExpiresAt: issued.Add(30 * time.Minute),
	}
}

// Verify only the expected player-to-country donation, exact amount, and challenge time window match.
func TestDonationRequiresMatchingIdentityAmountAndTime(t *testing.T) {
	c := donationTestChallenge()
	tx := receptionDonationTransaction{
		ID: "transaction", Money: "1.39",
		BuyerID: c.PlayerID, CountryID: c.CountryID,
		Type: "donation", CreatedAt: c.IssuedAt.Add(time.Minute),
	}
	if !donationMatches(tx, c) {
		t.Fatal("valid donation rejected")
	}

	for name, change := range map[string]func(*receptionDonationTransaction){
		"old": func(v *receptionDonationTransaction) {
			v.CreatedAt = c.IssuedAt.Add(-time.Second)
		},
		"at issuance": func(v *receptionDonationTransaction) {
			v.CreatedAt = c.IssuedAt
		},
		"late": func(v *receptionDonationTransaction) {
			v.CreatedAt = c.ExpiresAt.Add(time.Second)
		},
		"wrong donor": func(v *receptionDonationTransaction) {
			v.BuyerID = "other"
		},
		"wrong country": func(v *receptionDonationTransaction) {
			v.CountryID = "other"
		},
		"wrong amount": func(v *receptionDonationTransaction) {
			v.Money = "1.38"
		},
		"rounded amount": func(v *receptionDonationTransaction) {
			v.Money = "1.3899999"
		},
		"wrong type": func(v *receptionDonationTransaction) {
			v.Type = "purchase"
		},
		"goods": func(v *receptionDonationTransaction) {
			v.ItemCode = "iron"
		},
		"player recipient": func(v *receptionDonationTransaction) {
			v.SellerID = "other"
		},
		"missing id": func(v *receptionDonationTransaction) {
			v.ID = ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := tx
			change(&changed)
			if donationMatches(changed, c) {
				t.Fatal("invalid donation accepted")
			}
		})
	}
}

// donationTestTransport implements a mock HTTP transport so tests never call external services.
type donationTestTransport func(*http.Request) (*http.Response, error)

func (f donationTestTransport) RoundTrip(
	req *http.Request,
) (*http.Response, error) {
	return f(req)
}

// donationTestResponse builds a JSON HTTP response with a readable, closable body.
func donationTestResponse(status int, value any) *http.Response {
	body, _ := json.Marshal(value)
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(string(body))),
	}
}

// Verify the transaction lookup uses the donation filter and carries the cursor to the matching second page.
func TestDonationPaginationAndCurrentChallenge(t *testing.T) {
	c := donationTestChallenge()
	calls := 0

	api := &warEraClient{
		apiKey: "test",
		client: &http.Client{
			Transport: donationTestTransport(
				func(req *http.Request) (*http.Response, error) {
					calls++
					if req.URL.Path != "/trpc/transaction.getPaginatedTransactions" ||
						req.Method != http.MethodGet {
						t.Fatal("wrong endpoint")
					}
					var input struct {
						UserID string `json:"userId"`
						Type   string `json:"transactionType"`
						Cursor string `json:"cursor"`
					}
					if err := json.Unmarshal(
						[]byte(req.URL.Query().Get("input")), &input,
					); err != nil {
						t.Fatal(err)
					}
					if input.UserID != c.PlayerID || input.Type != "donation" {
						t.Fatal("wrong filter")
					}
					// Return no matches on the first page, but include a cursor so the lookup continues.
					if calls == 1 {
						return donationTestResponse(200, map[string]any{
							"result": map[string]any{
								"data": map[string]any{
									"items":      []any{},
									"nextCursor": "page-two",
								},
							},
						}), nil
					}
					if input.Cursor != "page-two" {
						t.Fatal("cursor lost")
					}
					tx := receptionDonationTransaction{
						ID: "transaction", Money: "1.39",
						BuyerID: c.PlayerID, CountryID: c.CountryID,
						Type: "donation", CreatedAt: c.IssuedAt.Add(time.Minute),
					}
					return donationTestResponse(200, map[string]any{
						"result": map[string]any{
							"data": map[string]any{
								"items": []receptionDonationTransaction{tx},
							},
						},
					}), nil
				},
			),
		},
	}

	tx, err := api.findReceptionDonation(context.Background(), c)
	if err != nil || tx == nil || tx.ID != "transaction" || calls != 2 {
		t.Fatalf("lookup: tx=%v err=%v calls=%d", tx, err, calls)
	}
}

// Verify a saved transaction proof allows identical retries but rejects a different applicant, server, or challenge.
func TestDonationProofCannotBeReusedByAnotherChallenge(t *testing.T) {
	// Simulate create-only Appwrite rows: duplicate IDs conflict and GET returns the stored JSON value.
	rows := map[string]string{}
	client := &http.Client{
		Transport: donationTestTransport(
			func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodPost {
					var payload struct {
						RowID string `json:"rowId"`
						Data  struct {
							Value string `json:"value"`
						} `json:"data"`
					}
					if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					if _, exists := rows[payload.RowID]; exists {
						return donationTestResponse(409, map[string]any{}), nil
					}
					rows[payload.RowID] = payload.Data.Value
					return donationTestResponse(201, map[string]any{}), nil
				}
				parts := strings.Split(req.URL.Path, "/")
				return donationTestResponse(200, map[string]any{
					"value": rows[parts[len(parts)-1]],
				}), nil
			},
		),
	}

	r := &receptionService{
		store: &appwriteArtwork{
			client:                client,
			receptionStateRowsURL: "https://appwrite.test/rows",
		},
	}
	c := donationTestChallenge()
	c.TransactionID = "one-transaction"
	c.VerifiedAt = c.IssuedAt.Add(time.Minute)

	if _, err := r.claimDonationProof(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	// Retrying the same challenge after restoring storage is allowed.
	if _, err := r.claimDonationProof(context.Background(), c); err != nil {
		t.Fatal(err)
	}

	for name, change := range map[string]func(*receptionDonationChallenge){
		"another applicant": func(v *receptionDonationChallenge) {
			v.OwnerID = "other"
		},
		"another server": func(v *receptionDonationChallenge) {
			v.GuildID = "other"
		},
		"new challenge": func(v *receptionDonationChallenge) {
			v.Code = "DON-new"
		},
	} {
		t.Run(name, func(t *testing.T) {
			other := c
			change(&other)
			if _, err := r.claimDonationProof(
				context.Background(), other,
			); err == nil {
				t.Fatal("transaction reused")
			}
		})
	}
}
