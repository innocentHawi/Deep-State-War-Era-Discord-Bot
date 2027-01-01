package main

import (
	"encoding/json"
	"errors"
	"testing"
)

// embassyNoticeFixture simulates durable saves and sends, with injectable storage or response failures.
type embassyNoticeFixture struct {
	saved                    []byte
	saves, sends, failSaveAt int
	failSend                 bool
}

// actions preserves only successful JSON saves to model the state recovered after restart.
func (f *embassyNoticeFixture) actions(
	record *receptionEmbassy,
) embassyAnnouncementActions {
	return embassyAnnouncementActions{
		save: func() error {
			f.saves++
			if f.saves == f.failSaveAt {
				return errors.New("storage unavailable")
			}

			var err error
			f.saved, err = json.Marshal(record)
			return err
		},
		send: func() (string, error) {
			f.sends++
			if f.failSend {
				return "", errors.New("response lost")
			}
			return "announcement-1", nil
		},
	}
}

// Verify registration and previously completed announcements cause no saves or sends.
func TestEmbassyAnnouncementSkipsRegisteredAndAlreadyAnnouncedChannels(
	t *testing.T,
) {
	for _, record := range []receptionEmbassy{
		{CreatedByBot: false},
		{CreatedByBot: true, AnnouncementState: "sent"},
	} {
		fixture := &embassyNoticeFixture{}

		if err := finishEmbassyAnnouncement(
			&record, fixture.actions(&record),
		); err != nil {
			t.Fatal(err)
		}

		if fixture.saves != 0 || fixture.sends != 0 {
			t.Fatal("existing channel caused an announcement")
		}
	}
}

// Verify a storage failure prevents delivery before its intent has been recorded.
func TestEmbassyAnnouncementDoesNotSendBeforeIntentSave(t *testing.T) {
	record := receptionEmbassy{
		CreatedByBot:      true,
		AnnouncementState: "pending",
	}
	fixture := &embassyNoticeFixture{failSaveAt: 1}

	if err := finishEmbassyAnnouncement(
		&record, fixture.actions(&record),
	); err == nil {
		t.Fatal("expected save failure")
	}

	if fixture.sends != 0 {
		t.Fatal("sent before intent was saved")
	}
}

// Verify a saved delivery receipt suppresses another announcement after restart.
func TestEmbassyAnnouncementDoesNotRepeatAfterRestart(t *testing.T) {
	record := receptionEmbassy{
		CreatedByBot:      true,
		AnnouncementState: "pending",
	}
	fixture := &embassyNoticeFixture{}

	if err := finishEmbassyAnnouncement(
		&record, fixture.actions(&record),
	); err != nil {
		t.Fatal(err)
	}

	var restored receptionEmbassy
	if err := json.Unmarshal(fixture.saved, &restored); err != nil {
		t.Fatal(err)
	}

	if err := finishEmbassyAnnouncement(
		&restored, fixture.actions(&restored),
	); err != nil {
		t.Fatal(err)
	}

	if fixture.sends != 1 ||
		restored.AnnouncementID != "announcement-1" {
		t.Fatal("announcement was repeated or receipt lost")
	}
}

// Verify uncertain sends and lost receipt saves retain sending state and cannot automatically ping again.
func TestEmbassyAnnouncementUncertainSendAndReceiptFailuresNeedReview(
	t *testing.T,
) {
	for _, tc := range []struct {
		name       string
		failSend   bool
		failSaveAt int
	}{
		{"lost send response", true, 0},
		{"lost receipt save", false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := receptionEmbassy{
				CreatedByBot:      true,
				AnnouncementState: "pending",
			}
			fixture := &embassyNoticeFixture{
				failSend:   tc.failSend,
				failSaveAt: tc.failSaveAt,
			}

			if err := finishEmbassyAnnouncement(
				&record, fixture.actions(&record),
			); err == nil {
				t.Fatal("expected uncertain delivery")
			}

			var restored receptionEmbassy
			if err := json.Unmarshal(
				fixture.saved, &restored,
			); err != nil {
				t.Fatal(err)
			}

			if err := finishEmbassyAnnouncement(
				&restored, fixture.actions(&restored),
			); err == nil {
				t.Fatal("uncertain send wasn't referred for review")
			}

			if fixture.sends != 1 {
				t.Fatal("uncertain announcement was sent twice")
			}
		})
	}
}
