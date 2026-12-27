package main

import "time"

// Keep a bounded snapshot of the most recent completed revocation.
type receptionEmbassyRevocation struct {
	CountryID string `json:"country_id"`
	ChannelID string `json:"channel_id,omitempty"`
	RoleID    string `json:"role_id,omitempty"`
	RevokedBy string `json:"revoked_by,omitempty"`
	Revision  int64  `json:"revision"`
}

// freshEmbassyReapplication requires verified foreign ownership and a complete, recent eligibility result.
func freshEmbassyReapplication(
	verification *receptionVerification,
	now time.Time,
) bool {
	// Reject missing ownership details and Kenyan citizenship before considering government eligibility.
	if verification == nil ||
		verification.State != "verified" ||
		verification.PlayerID == "" ||
		verification.VerifiedAt.IsZero() ||
		verification.CountryID == "" ||
		verification.CountryID == kenyaFeedCountryID {
		return false
	}

	// A positive eligibility state also needs country details, at least one office, and a check time.
	eligibility := verification.Eligibility
	if eligibility == nil ||
		eligibility.State != "eligible" ||
		eligibility.CountryName == "" ||
		eligibility.CountryCode == "" ||
		len(eligibility.Positions) == 0 ||
		eligibility.CheckedAt.IsZero() {
		return false
	}

	// Reject future-dated checks and checks older than two minutes.
	age := now.Sub(eligibility.CheckedAt)
	return age >= 0 && age <= 2*time.Minute
}

// embassyRevocationSnapshot copies the identifying details of a completed revocation.
func embassyRevocationSnapshot(
	admission receptionEmbassyAdmission,
) *receptionEmbassyRevocation {
	return &receptionEmbassyRevocation{
		CountryID: admission.CountryID,
		ChannelID: admission.ChannelID,
		RoleID:    admission.RoleID,
		RevokedBy: admission.RevokedBy,
		Revision:  admission.Revision,
	}
}

// retainEmbassyHistory carries forward staff history while keeping only the latest revocation snapshot.
func retainEmbassyHistory(
	previous receptionEmbassyAdmission,
	next *receptionEmbassyAdmission,
	found bool,
) {
	// A new automatic application must not inherit an old staff approval.
	if next.ApprovedBy == "" && !next.Reapplication {
		next.ApprovedBy = previous.ApprovedBy
	}

	next.RevokedBy = previous.RevokedBy
	next.LastRevocation = previous.LastRevocation

	if found && previous.State == "revoked" {
		// Also handle records created before the snapshot field existed.
		next.LastRevocation = embassyRevocationSnapshot(previous)
	}
}
