package main

import (
	"fmt"
	"sync"
	"time"
)

// battleDamageSample records cumulative damage for one round at a particular observation.
// requestedAt orders requests; observedAt measures the interval between returned readings.
type battleDamageSample struct {
	roundID        string
	requestedAt    time.Time
	observedAt     time.Time
	attackerDamage int64
	defenderDamage int64
}

// battleHistoryEntry keeps the comparison baseline and the newest processed request time.
type battleHistoryEntry struct {
	baseline      battleDamageSample
	latestRequest time.Time
}

// battleHistoryStore holds in-memory baselines, protected against concurrent report requests.
type battleHistoryStore struct {
	mu      sync.Mutex
	entries map[string]battleHistoryEntry
}

// battleDamageComparison holds observed damage rates and signed attacker-minus-defender gaps.
// A positive gap means the attacker leads; a negative gap means the defender leads.
type battleDamageComparison struct {
	elapsed           time.Duration
	attackerPerMinute float64
	defenderPerMinute float64
	previousGap       int64
	currentGap        int64
}

// compare keeps separate baselines for each battle and round.
// It returns either a valid comparison or an explanation of why no comparison is available.
func (store *battleHistoryStore) compare(
	battleID string,
	current battleDamageSample,
) (*battleDamageComparison, string) {
	// Keep lookup, validation, and baseline updates together so reports cannot race.
	store.mu.Lock()
	defer store.mu.Unlock()

	if store.entries == nil {
		store.entries = make(map[string]battleHistoryEntry)
	}

	// Discard old baselines as new reports arrive.
	for key, entry := range store.entries {
		if current.observedAt.Sub(entry.baseline.observedAt) > 30*time.Minute {
			delete(store.entries, key)
		}
	}

	// A new round gets its own baseline even when the battle ID stays the same.
	key := battleID + ":" + current.roundID
	entry, exists := store.entries[key]

	// Reset both the baseline and request-order marker to this reading when needed.
	saveBaseline := func() {
		store.entries[key] = battleHistoryEntry{
			baseline:      current,
			latestRequest: current.requestedAt,
		}
	}

	if !exists {
		// The first reading establishes a starting point; it cannot provide a rate yet.
		saveBaseline()
		return nil, "First reading saved for this round. " +
			"Request another report after at least a minute."
	}

	// A slower, older request must not replace a newer reading.
	if !current.requestedAt.After(entry.latestRequest) {
		return nil, "A newer request has already been processed. " +
			"This reading was excluded from the trend comparison."
	}

	// Record request order even if this reading cannot produce a valid comparison.
	entry.latestRequest = current.requestedAt
	store.entries[key] = entry

	previous := entry.baseline
	elapsed := current.observedAt.Sub(previous.observedAt)

	if elapsed <= 0 {
		return nil, "The reading times could not be compared. Request a fresh report."
	}

	if elapsed > 15*time.Minute {
		// Avoid projecting trends from a stale baseline; start a new observation interval.
		saveBaseline()
		return nil, "The previous reading is over 15 minutes old. " +
			"A fresh baseline has been saved."
	}

	// Lower totals in the same round cannot produce a valid damage rate.
	if current.attackerDamage < previous.attackerDamage ||
		current.defenderDamage < previous.defenderDamage {
		return nil, "The API returned lower damage totals for the same round. " +
			"This reading was excluded from the trend comparison."
	}

	if elapsed < time.Minute {
		// Keep the existing baseline so closely spaced reports can accumulate enough time.
		return nil, "The baseline is still collecting time. " +
			"Allow at least a minute between comparison readings."
	}

	// Rates are average increases in cumulative damage over the observed interval.
	minutes := elapsed.Minutes()

	comparison := &battleDamageComparison{
		elapsed: elapsed,
		attackerPerMinute: float64(
			current.attackerDamage-previous.attackerDamage,
		) / minutes,
		defenderPerMinute: float64(
			current.defenderDamage-previous.defenderDamage,
		) / minutes,
		previousGap: previous.attackerDamage - previous.defenderDamage,
		currentGap:  current.attackerDamage - current.defenderDamage,
	}

	// The next comparison starts from this successful reading.
	saveBaseline()
	return comparison, ""
}

// summary describes observed rates, changes in the lead, and a conditional overtake estimate.
func (comparison *battleDamageComparison) summary(
	attackerName, defenderName string,
) string {
	// Round the displayed interval to seconds and the displayed rates to whole damage/minute.
	text := fmt.Sprintf(
		"Observed over **%s**:\n"+
			"**%s** · approximately **%.0f damage/min**\n"+
			"**%s** · approximately **%.0f damage/min**",
		comparison.elapsed.Round(time.Second),
		attackerName,
		comparison.attackerPerMinute,
		defenderName,
		comparison.defenderPerMinute,
	)

	if comparison.currentGap == 0 {
		// A tied snapshot has no current leader or trailing side to project from.
		return text + "\n\nDamage totals are currently tied."
	}

	// Start with an attacker lead, then swap sides when the signed gap is negative.
	// A positive catchUpRate means the trailing side is dealing damage faster.
	leader, trailing := attackerName, defenderName
	catchUpRate := comparison.defenderPerMinute -
		comparison.attackerPerMinute

	if comparison.currentGap < 0 {
		leader, trailing = defenderName, attackerName
		catchUpRate = comparison.attackerPerMinute -
			comparison.defenderPerMinute
	}

	// Compare gap magnitudes separately from their signs, which identify the leading side.
	previousGap := absoluteBattleGap(comparison.previousGap)
	currentGap := absoluteBattleGap(comparison.currentGap)

	// Opposite nonzero signs show that the lead changed sides during the interval.
	changedSides := (comparison.previousGap > 0 && comparison.currentGap < 0) ||
		(comparison.previousGap < 0 && comparison.currentGap > 0)

	switch {
	case changedSides:
		text += fmt.Sprintf(
			"\n\n**%s overtook %s in damage** during this interval.",
			leader, trailing,
		)
	case currentGap < previousGap:
		text += fmt.Sprintf(
			"\n\n**%s is catching up.** The damage gap shrank by **%s**.",
			trailing,
			formatBattleInteger(previousGap-currentGap),
		)
	case currentGap > previousGap:
		text += fmt.Sprintf(
			"\n\n**%s's damage lead grew by %s.**",
			leader,
			formatBattleInteger(currentGap-previousGap),
		)
	default:
		text += "\n\nThe damage gap remained unchanged."
	}

	if catchUpRate <= 0 {
		// The trailing side cannot close the gap if its observed rate is no higher.
		return text + "\nNo damage overtake is projected at these observed rates."
	}

	// One extra damage moves the trailing side ahead rather than tying.
	minutesToOvertake := (float64(currentGap) + 1) / catchUpRate

	// Use broad wording for very short or very long estimates instead of precise-looking times.
	var estimate string
	switch {
	case minutesToOvertake < 1:
		estimate = "under a minute"
	case minutesToOvertake > 24*60:
		estimate = "more than 24 hours"
	default:
		estimate = fmt.Sprintf("about %.1f minutes", minutesToOvertake)
	}

	// This projection assumes both rates stay unchanged; it does not predict when the round ends.
	text += fmt.Sprintf(
		"\n**%s could overtake in damage in %s**, "+
			"if both observed rates continue. The round may end first.",
		trailing,
		estimate,
	)

	return text
}

// absoluteBattleGap returns the gap's magnitude without identifying which side leads.
func absoluteBattleGap(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}
