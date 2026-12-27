package main

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

// citizenActionFixture simulates storage and Discord actions, tracking calls and injected failures.
type citizenActionFixture struct {
	saved         []byte
	saves         int
	failSaveAt    int
	failRole      string
	failRemoval   bool
	failSend      bool
	roleCalls     int
	removalCalls  int
	announcements int
}

// actions supplies deterministic callbacks so admission behavior can be tested without external services.
func (f *citizenActionFixture) actions(
	admission *receptionCitizenAdmission,
) citizenAdmissionActions {
	return citizenAdmissionActions{
		// Keep only successfully saved JSON so restart tests recover the last persisted state.
		save: func() error {
			f.saves++
			if f.saves == f.failSaveAt {
				return errors.New("storage unavailable")
			}
			var err error
			f.saved, err = json.Marshal(admission)
			return err
		},
		addRole: func(id string) error {
			f.roleCalls++
			if id == f.failRole {
				return errors.New("role denied")
			}
			return nil
		},
		removeUnverified: func() error {
			f.removalCalls++
			if f.failRemoval {
				return errors.New("removal denied")
			}
			return nil
		},
		// A failed send simulates an uncertain response after the request, not a confirmed rejection.
		announce: func() (string, error) {
			f.announcements++
			if f.failSend {
				return "", errors.New("response lost after request")
			}
			return "notice-1", nil
		},
	}
}

// newCitizenAdmissionFixture starts with two citizen roles and an unsent welcome announcement.
func newCitizenAdmissionFixture() *receptionCitizenAdmission {
	return &receptionCitizenAdmission{
		GuildID:             "guild",
		OwnerID:             "owner",
		PlayerID:            "player",
		ApprovedBy:          "officer",
		RoleIDs:             []string{"citizen", "community"},
		UnverifiedRoleID:    "unverified",
		State:               "pending",
		AnnouncementChannel: "lobby",
		AnnouncementText:    "Welcome!",
		AnnouncementState:   "pending",
	}
}

// restart discards in-memory changes by reconstructing admission from the last successful save.
func (f *citizenActionFixture) restart(
	t *testing.T,
) *receptionCitizenAdmission {
	t.Helper()

	var admission receptionCitizenAdmission
	if err := json.Unmarshal(f.saved, &admission); err != nil {
		t.Fatal(err)
	}
	return &admission
}

// Verify that storage or role failures stop admission before Unverified removal and announcements.
func TestCitizenDoesNotRemoveUnverifiedBeforeAllRolesAndProgressSave(
	t *testing.T,
) {
	for _, tc := range []struct {
		name       string
		failSaveAt int
		failRole   string
	}{
		{name: "initial storage failure", failSaveAt: 1},
		{name: "second role failure", failRole: "community"},
		{name: "role progress save failure", failSaveAt: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			admission := newCitizenAdmissionFixture()
			fixture := &citizenActionFixture{
				failSaveAt: tc.failSaveAt,
				failRole:   tc.failRole,
			}

			if _, err := finishCitizenAdmission(
				admission, fixture.actions(admission),
			); err == nil {
				t.Fatal("expected admission failure")
			}

			if fixture.removalCalls != 0 || fixture.announcements != 0 {
				t.Fatal("incomplete roles removed Unverified or announced success")
			}

			if tc.failSaveAt == 1 && fixture.roleCalls != 0 {
				t.Fatal("roles changed before intent was saved")
			}
		})
	}
}

// Verify a failed Unverified removal can resume from saved progress and announce only after success.
func TestCitizenRemovalFailureCanResumeAfterRestart(t *testing.T) {
	admission := newCitizenAdmissionFixture()
	fixture := &citizenActionFixture{failRemoval: true}

	if _, err := finishCitizenAdmission(
		admission, fixture.actions(admission),
	); err == nil {
		t.Fatal("expected removal failure")
	}

	if fixture.announcements != 0 {
		t.Fatal("announced before Unverified removal succeeded")
	}

	admission = fixture.restart(t)
	fixture.failRemoval = false

	if _, err := finishCitizenAdmission(
		admission, fixture.actions(admission),
	); err != nil {
		t.Fatal(err)
	}

	if admission.State != "admitted" || fixture.announcements != 1 {
		t.Fatalf(
			"state=%s announcements=%d",
			admission.State, fixture.announcements,
		)
	}
}

// Verify retrying completed admission reapplies roles while preserving the welcome and original approval time.
func TestCitizenCompletedAdmissionReconcilesRolesWithoutRepeatingAnnouncement(
	t *testing.T,
) {
	admission := newCitizenAdmissionFixture()
	fixture := &citizenActionFixture{}

	if _, err := finishCitizenAdmission(
		admission, fixture.actions(admission),
	); err != nil {
		t.Fatal(err)
	}

	approvedAt := admission.ApprovedAt
	admission = fixture.restart(t)

	if _, err := finishCitizenAdmission(
		admission, fixture.actions(admission),
	); err != nil {
		t.Fatal(err)
	}

	if fixture.announcements != 1 ||
		fixture.removalCalls != 2 ||
		fixture.roleCalls != 4 {
		t.Fatalf(
			"announcements=%d removals=%d role calls=%d",
			fixture.announcements,
			fixture.removalCalls,
			fixture.roleCalls,
		)
	}

	if !admission.ApprovedAt.Equal(approvedAt) {
		t.Fatal("retry changed original approval time")
	}
}

// Verify a send with an uncertain result is not repeated after restoring the saved sending state.
func TestCitizenUncertainAnnouncementIsNotRepeatedAfterRestart(
	t *testing.T,
) {
	admission := newCitizenAdmissionFixture()
	fixture := &citizenActionFixture{failSend: true}

	warning, err := finishCitizenAdmission(
		admission, fixture.actions(admission),
	)
	if err != nil || warning == "" || admission.State != "admitted" {
		t.Fatalf("warning=%q error=%v", warning, err)
	}

	admission = fixture.restart(t)
	fixture.failSend = false

	if _, err := finishCitizenAdmission(
		admission, fixture.actions(admission),
	); err != nil {
		t.Fatal(err)
	}

	if fixture.announcements != 1 {
		t.Fatal("uncertain announcement was repeated")
	}
}

// Verify a changed role bundle is applied on retry without posting another welcome.
func TestCitizenUpdatedRoleBundleDoesNotRepeatWelcome(t *testing.T) {
	admission := newCitizenAdmissionFixture()
	fixture := &citizenActionFixture{}

	if _, err := finishCitizenAdmission(
		admission, fixture.actions(admission),
	); err != nil {
		t.Fatal(err)
	}

	admission = fixture.restart(t)
	admission.RoleIDs = append(admission.RoleIDs, "new-community-role")

	if _, err := finishCitizenAdmission(
		admission, fixture.actions(admission),
	); err != nil {
		t.Fatal(err)
	}

	if fixture.roleCalls != 5 || fixture.announcements != 1 {
		t.Fatalf(
			"role calls=%d announcements=%d",
			fixture.roleCalls, fixture.announcements,
		)
	}
}

// Verify a successful send followed by receipt-save failure does not cause duplicate delivery on retry.
func TestCitizenLostAnnouncementReceiptDoesNotRepeatDelivery(
	t *testing.T,
) {
	admission := newCitizenAdmissionFixture()
	// The fifth save records the announcement receipt; the earlier sending intent remains persisted.
	fixture := &citizenActionFixture{failSaveAt: 5}

	if _, err := finishCitizenAdmission(
		admission, fixture.actions(admission),
	); err == nil {
		t.Fatal("expected receipt save failure")
	}

	admission = fixture.restart(t)

	if _, err := finishCitizenAdmission(
		admission, fixture.actions(admission),
	); err != nil {
		t.Fatal(err)
	}

	if fixture.announcements != 1 {
		t.Fatal("lost receipt caused duplicate announcement")
	}
}

// Verify ownership proof, server/member/player identity, and the supplied current citizenship must all match.
func TestCitizenRequiresMatchingVerifiedAccountAndFreshKenyanCitizenship(
	t *testing.T,
) {
	for _, tc := range []struct {
		name    string
		guild   string
		owner   string
		player  string
		country string
		proof   bool
		allowed bool
	}{
		{"verified Kenyan", "guild", "owner", "player", kenyaFeedCountryID, true, true},
		{"foreign player", "guild", "owner", "player", "foreign", true, false},
		{"wrong guild", "other", "owner", "player", kenyaFeedCountryID, true, false},
		{"wrong owner", "guild", "other", "player", kenyaFeedCountryID, true, false},
		{"wrong player", "guild", "owner", "other", kenyaFeedCountryID, true, false},
		{"missing proof", "guild", "owner", "player", kenyaFeedCountryID, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			link := &receptionAccountLink{
				GuildID:   tc.guild,
				DiscordID: tc.owner,
				PlayerID:  "player",
			}
			if tc.proof {
				link.VerifiedAt = time.Now()
			}

			player := receptionPlayer{
				ID:      tc.player,
				Country: tc.country,
			}

			err := validateCitizenAccount(
				link, player, "guild", "owner",
			)
			if (err == nil) != tc.allowed {
				t.Fatalf("allowed=%v error=%v", tc.allowed, err)
			}
		})
	}
}

// Verify command visibility alone grants no access: only reception staff or Administrator may approve.
func TestCitizenCommandRequiresReceptionStaffEvenWhenVisible(
	t *testing.T,
) {
	settings := &receptionSettings{
		StaffRoleIDs: []string{"staff"},
	}
	member := &discordgo.Member{
		User:  &discordgo.User{ID: "member"},
		Roles: []string{"citizen"},
	}

	if receptionCitizenStaff(member, settings, "guild") {
		t.Fatal("ordinary citizen was allowed to approve members")
	}

	member.Roles = []string{"staff"}
	if !receptionCitizenStaff(member, settings, "guild") {
		t.Fatal("reception staff was denied")
	}

	member.Roles = nil
	member.Permissions = discordgo.PermissionAdministrator
	if !receptionCitizenStaff(member, settings, "guild") {
		t.Fatal("administrator was denied")
	}

	// Even a configured staff entry must not treat @everyone as reception staff.
	member.Permissions = 0
	member.Roles = []string{"guild"}
	settings.StaffRoleIDs = []string{"guild"}

	if receptionCitizenStaff(member, settings, "guild") {
		t.Fatal("everyone was treated as reception staff")
	}
}
