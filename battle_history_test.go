package main

import (
	"strings"
	"testing"
	"time"
)

func TestBattleHistoryDamageComparison(t *testing.T) {
	var store battleHistoryStore
	start := time.Date(2026, time.November, 21, 12, 0, 0, 0, time.UTC)

	first := battleDamageSample{
		roundID:        "round-one",
		requestedAt:    start.Add(-time.Second),
		observedAt:     start,
		attackerDamage: 1_000_000,
		defenderDamage: 500_000,
	}

	if result, _ := store.compare("battle-one", first); result != nil {
		t.Fatal("first reading should establish a baseline")
	}

	// An early reading must leave the original baseline in place.
	early := first
	early.requestedAt = start.Add(29 * time.Second)
	early.observedAt = start.Add(30 * time.Second)
	early.attackerDamage = 1_005_000
	early.defenderDamage = 530_000

	if result, _ := store.compare("battle-one", early); result != nil {
		t.Fatal("a reading under one minute should not produce a rate")
	}

	second := first
	second.requestedAt = start.Add(119 * time.Second)
	second.observedAt = start.Add(2 * time.Minute)
	second.attackerDamage = 1_020_000
	second.defenderDamage = 620_000

	result, note := store.compare("battle-one", second)
	if result == nil {
		t.Fatalf("expected a comparison, got %q", note)
	}

	if result.attackerPerMinute != 10_000 ||
		result.defenderPerMinute != 60_000 {
		t.Fatalf("incorrect damage rates: %+v", result)
	}

	if result.previousGap != 500_000 || result.currentGap != 400_000 {
		t.Fatalf("incorrect damage gaps: %+v", result)
	}

	if !strings.Contains(result.summary("Iran", "Lithuania"), "8.0 minutes") {
		t.Fatal("expected an approximately eight-minute damage overtake")
	}

	// A new round must establish its own baseline.
	newRound := second
	newRound.roundID = "round-two"
	newRound.requestedAt = start.Add(3 * time.Minute)
	newRound.observedAt = newRound.requestedAt
	newRound.attackerDamage = 100
	newRound.defenderDamage = 200

	if result, _ := store.compare("battle-one", newRound); result != nil {
		t.Fatal("different rounds must not be compared")
	}
}
