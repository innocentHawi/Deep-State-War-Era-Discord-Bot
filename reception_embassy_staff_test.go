package main

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestEmbassyGrantRespectsSavedRevocation(t *testing.T) {
	for _, tc := range []struct {
		name, state     string
		manual, allowed bool
	}{
		{"automatic revoked", "revoked", false, false},
		{"manual reinstatement", "revoked", true, true},
		{"automatic revoking", "revoking", false, false},
		{"manual while revoking", "revoking", true, false},
		{"automatic normal retry", "admitted", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := receptionEmbassyAdmission{
				GuildID:   "g",
				OwnerID:   "o",
				PlayerID:  "p",
				CountryID: "c",
				RoleID:    "r",
				State:     tc.state,
			}
			next := receptionEmbassyAdmission{
				GuildID:   "g",
				OwnerID:   "o",
				PlayerID:  "p",
				CountryID: "c",
			}
			if tc.manual {
				next.ApprovedBy = "staff"
			}

			allowed, err := embassyGrantAllowed(
				previous, next, true, "r",
			)
			if err != nil || allowed != tc.allowed {
				t.Fatalf("allowed=%v error=%v", allowed, err)
			}
		})
	}
}

func TestEmbassyGrantRequiresMatchingIdentityAndRevocationBeforeCountryChange(
	t *testing.T,
) {
	previous := receptionEmbassyAdmission{
		GuildID:   "g",
		OwnerID:   "o",
		PlayerID:  "p",
		CountryID: "old",
		RoleID:    "r",
		State:     "admitted",
	}
	next := receptionEmbassyAdmission{
		GuildID:    "g",
		OwnerID:    "o",
		PlayerID:   "p",
		CountryID:  "new",
		ApprovedBy: "staff",
	}

	if allowed, err := embassyGrantAllowed(
		previous, next, true, "r",
	); allowed || err == nil {
		t.Fatal("country changed without revoking the old admission")
	}

	previous.State = "revoked"

	if allowed, err := embassyGrantAllowed(
		previous, next, true, "r",
	); !allowed || err != nil {
		t.Fatal("staff reinstatement after revocation was refused")
	}

	next.PlayerID = "someone-else"

	if allowed, err := embassyGrantAllowed(
		previous, next, true, "r",
	); allowed || err == nil {
		t.Fatal("account mismatch was accepted")
	}
}

func TestEmbassyStaleConfirmationIsRejected(t *testing.T) {
	admission := receptionEmbassyAdmission{Revision: 4}

	if err := checkEmbassyConfirmation(admission, 3); err == nil {
		t.Fatal("stale confirmation accepted")
	}
	if err := checkEmbassyConfirmation(admission, 4); err != nil {
		t.Fatal(err)
	}
}

func TestEmbassyAutomaticRefreshDoesNotInvalidateStaffConfirmation(
	t *testing.T,
) {
	previous := receptionEmbassyAdmission{
		State:    "admitted",
		Revision: 4,
	}
	next := receptionEmbassyAdmission{}

	if got := embassyAdmissionRevision(
		previous, next, true,
	); got != 4 {
		t.Fatal("automatic refresh invalidated staff confirmation")
	}

	next.ApprovedBy = "staff"

	if got := embassyAdmissionRevision(
		previous, next, true,
	); got != 5 {
		t.Fatal("staff approval did not invalidate old confirmation")
	}
}

func TestEmbassyRevocationSavesIntentBeforeDiscordChanges(t *testing.T) {
	admission := receptionEmbassyAdmission{
		State:           "admitted",
		AccessGranted:   true,
		DiplomatGranted: true,
	}

	changed := false

	err := finishEmbassyRevocation(
		&admission,
		"staff",
		embassyRevocationActions{
			save: func() error {
				return errors.New("storage offline")
			},
			denyChannel: func() error {
				changed = true
				return nil
			},
			removeDiplomat: func() error {
				changed = true
				return nil
			},
		},
	)

	if err == nil || changed {
		t.Fatal("Discord changed before revocation intent was saved")
	}
}

func TestEmbassyRevocationFailureBlocksAutomaticGrantAndResumesAfterRestart(
	t *testing.T,
) {
	admission := receptionEmbassyAdmission{
		GuildID:         "g",
		OwnerID:         "o",
		PlayerID:        "p",
		CountryID:       "c",
		RoleID:          "r",
		State:           "admitted",
		AccessGranted:   true,
		DiplomatGranted: true,
	}

	var saved []byte
	failRole := true

	actions := embassyRevocationActions{
		save: func() error {
			var err error
			saved, err = json.Marshal(admission)
			return err
		},
		denyChannel: func() error {
			return nil
		},
		removeDiplomat: func() error {
			if failRole {
				return errors.New("role removal failed")
			}
			return nil
		},
	}

	if err := finishEmbassyRevocation(
		&admission, "staff", actions,
	); err == nil {
		t.Fatal("expected incomplete revocation")
	}

	// Reload the last durable state as a restarted bot would.
	if err := json.Unmarshal(saved, &admission); err != nil {
		t.Fatal(err)
	}

	next := receptionEmbassyAdmission{
		GuildID:   "g",
		OwnerID:   "o",
		PlayerID:  "p",
		CountryID: "c",
	}

	if allowed, err := embassyGrantAllowed(
		admission, next, true, "r",
	); allowed || err != nil {
		t.Fatal("incomplete revocation permitted an automatic grant")
	}

	failRole = false

	if err := finishEmbassyRevocation(
		&admission, "staff", actions,
	); err != nil {
		t.Fatal(err)
	}

	if admission.State != "revoked" ||
		admission.AccessGranted ||
		admission.DiplomatGranted {
		t.Fatal("retry did not complete revocation")
	}

	if err := checkEmbassyConfirmation(admission, 0); err == nil {
		t.Fatal("old confirmation remained valid")
	}
}
