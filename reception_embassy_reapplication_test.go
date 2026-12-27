package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// freshEmbassyApplicationFixture combines established ownership proof with a fresh positive foreign-government check.
func freshEmbassyApplicationFixture(
	now time.Time,
) *receptionVerification {
	return &receptionVerification{
		PlayerID:  "player",
		CountryID: "italy",
		State:     "verified",
		// Ownership proof may be old; the government eligibility result must be recent.
		VerifiedAt: now.Add(-365 * 24 * time.Hour),
		Eligibility: &receptionEligibility{
			State:       "eligible",
			CountryName: "Italy",
			CountryCode: "IT",
			Positions:   []string{"Minister of Defense"},
			CheckedAt:   now,
		},
	}
}

// Verify stale, future, missing, incomplete, or ineligible data cannot authorize automatic reapplication.
func TestEmbassyReapplicationRequiresFreshPositiveEligibility(t *testing.T) {
	now := time.Now().UTC()

	for _, tc := range []struct {
		name    string
		change  func(*receptionVerification)
		allowed bool
	}{
		{
			"fresh official with existing ownership proof",
			func(v *receptionVerification) {},
			true,
		},
		{
			"stale government check",
			func(v *receptionVerification) {
				v.Eligibility.CheckedAt = now.Add(-3 * time.Minute)
			},
			false,
		},
		{
			"future government check",
			func(v *receptionVerification) {
				v.Eligibility.CheckedAt = now.Add(time.Minute)
			},
			false,
		},
		{
			"government check unavailable",
			func(v *receptionVerification) {
				v.Eligibility.State = "pending"
			},
			false,
		},
		{
			"not a government official",
			func(v *receptionVerification) {
				v.Eligibility.State = "review"
				v.Eligibility.Positions = nil
			},
			false,
		},
		{
			"missing office details",
			func(v *receptionVerification) {
				v.Eligibility.Positions = nil
			},
			false,
		},
		{
			"unresolved country",
			func(v *receptionVerification) {
				v.Eligibility.CountryCode = ""
			},
			false,
		},
		{
			"Kenyan citizen",
			func(v *receptionVerification) {
				v.CountryID = kenyaFeedCountryID
			},
			false,
		},
		{
			"unverified ownership",
			func(v *receptionVerification) {
				v.VerifiedAt = time.Time{}
			},
			false,
		},
		{
			"missing player",
			func(v *receptionVerification) {
				v.PlayerID = ""
			},
			false,
		},
		{
			"no eligibility response",
			func(v *receptionVerification) {
				v.Eligibility = nil
			},
			false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verification := freshEmbassyApplicationFixture(now)
			tc.change(verification)

			if got := freshEmbassyReapplication(
				verification, now,
			); got != tc.allowed {
				t.Fatalf(
					"allowed=%v; expected %v",
					got, tc.allowed,
				)
			}
		})
	}
}

// Verify a fresh application may use the same or a new country only after revocation completes.
func TestEmbassyReapplicationAllowsSameCountryOrNewCountryAfterCompletedRevocation(
	t *testing.T,
) {
	previous := receptionEmbassyAdmission{
		GuildID:   "guild",
		OwnerID:   "owner",
		PlayerID:  "player",
		CountryID: "china",
		RoleID:    "diplomat",
		State:     "revoked",
	}

	for _, countryID := range []string{"china", "italy"} {
		t.Run(countryID, func(t *testing.T) {
			now := time.Now().UTC()
			verification := freshEmbassyApplicationFixture(now)
			verification.CountryID = countryID

			if countryID == "china" {
				verification.Eligibility.CountryName = "China"
				verification.Eligibility.CountryCode = "CN"
			}

			next := receptionEmbassyAdmission{
				GuildID:   "guild",
				OwnerID:   "owner",
				PlayerID:  "player",
				CountryID: countryID,
				Reapplication: freshEmbassyReapplication(
					verification, now,
				),
			}

			allowed, err := embassyGrantAllowed(
				previous, next, true, "diplomat",
			)
			if err != nil || !allowed {
				t.Fatalf("fresh application refused: %v", err)
			}

			// A pending revocation blocks reapplication even when the new check is positive.
			incomplete := previous
			incomplete.State = "revoking"

			if allowed, err := embassyGrantAllowed(
				incomplete, next, true, "diplomat",
			); err != nil || allowed {
				t.Fatalf(
					"incomplete revocation allowed=%v error=%v",
					allowed, err,
				)
			}

			// A fresh-check marker does not bypass the saved account identity requirement.
			next.PlayerID = "different-player"

			if allowed, err := embassyGrantAllowed(
				previous, next, true, "diplomat",
			); err == nil || allowed {
				t.Fatal("reapplication bypassed account identity checks")
			}
		})
	}
}

// Verify the freshness guard rejects stale reapplications before using either external connection.
func TestEmbassyReapplicationRejectsStaleProofBeforeStorageOrDiscord(
	t *testing.T,
) {
	verification := freshEmbassyApplicationFixture(time.Now().UTC())
	verification.Eligibility.CheckedAt = time.Now().UTC().Add(
		-10 * time.Minute,
	)

	// No storage or Discord connection is available: the guard must stop first.
	service := &receptionService{}

	err := service.grantEmbassyAdmission(
		context.Background(),
		nil,
		nil,
		&receptionTicket{Verification: verification},
		&receptionEmbassyAdmission{Reapplication: true},
	)
	if err == nil {
		t.Fatal("stale reapplication reached storage or Discord")
	}
}

// Verify automatic reapplication retains revocation history without inheriting old staff approval.
func TestEmbassyReapplicationRetainsRevocationWithoutOldApprovalLabel(
	t *testing.T,
) {
	previous := receptionEmbassyAdmission{
		CountryID:  "china",
		ChannelID:  "china-channel",
		RoleID:     "diplomat",
		State:      "revoked",
		ApprovedBy: "old-approver",
		RevokedBy:  "revoking-staff",
		Revision:   4,
	}

	next := receptionEmbassyAdmission{
		CountryID:     "italy",
		Reapplication: true,
	}

	retainEmbassyHistory(previous, &next, true)

	if next.ApprovedBy != "" {
		t.Fatal("automatic reapplication inherited an old staff approval")
	}

	if next.LastRevocation == nil ||
		next.LastRevocation.CountryID != "china" ||
		next.LastRevocation.ChannelID != "china-channel" ||
		next.LastRevocation.RevokedBy != "revoking-staff" {
		t.Fatal("previous embassy revocation was lost")
	}

	// Simulate storage to ensure the temporary marker is omitted while revocation history survives.
	encoded, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}

	var restored receptionEmbassyAdmission
	if err := json.Unmarshal(encoded, &restored); err != nil {
		t.Fatal(err)
	}

	if restored.Reapplication {
		t.Fatal("fresh-check marker was persisted and could be reused")
	}

	if restored.LastRevocation == nil ||
		restored.LastRevocation.Revision != 4 {
		t.Fatal("revocation snapshot did not survive storage")
	}

	// A new explicit staff approval keeps its own attribution when history is carried forward.
	manual := receptionEmbassyAdmission{
		ApprovedBy: "new-approver",
	}
	retainEmbassyHistory(previous, &manual, true)

	if manual.ApprovedBy != "new-approver" {
		t.Fatal("explicit staff approval attribution changed")
	}
}
