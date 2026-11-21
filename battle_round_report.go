package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/bwmarrin/discordgo"
)

// warEraLiveRound maps the live round's damage, scores, and scoring-tick details.
// Pointer fields let validation distinguish missing values from valid zero or false values.
type warEraLiveRound struct {
	RoundID          string `json:"roundId"`
	IsActive         *bool  `json:"isActive"`
	AttackerDamages  *int64 `json:"attackerDamages"`
	DefenderDamages  *int64 `json:"defenderDamages"`
	AttackerPoints   *int64 `json:"attackerPoints"`
	DefenderPoints   *int64 `json:"defenderPoints"`
	ActualTickPoints *int64 `json:"actualTickPoints"`
	NextTickAt       string `json:"nextTickAt"`
}

// warEraLiveBattleData holds the battle status and an optional current round.
type warEraLiveBattleData struct {
	Battle *struct {
		IsActive *bool `json:"isActive"`
	} `json:"battle"`

	Round *warEraLiveRound `json:"round"`
}

// getLiveBattleData fetches a live snapshot and validates statistics for an active round.
func (api *warEraClient) getLiveBattleData(
	ctx context.Context,
	battleID string,
) (*warEraLiveBattleData, error) {
	var data warEraLiveBattleData

	// Reuse the shared API authentication, response decoding, and context cancellation.
	err := api.get(
		ctx,
		"battle.getLiveBattleData",
		map[string]string{"battleId": battleID},
		&data,
	)
	if err != nil {
		return nil, err
	}

	// Require an explicit battle status before checking whether round data is needed.
	if data.Battle == nil || data.Battle.IsActive == nil {
		return nil, fmt.Errorf("live battle response is missing battle status")
	}

	// An ended battle or a gap between rounds can have no active round.
	if !*data.Battle.IsActive || data.Round == nil {
		return &data, nil
	}

	round := data.Round
	// An inactive round does not need the active-round statistics checked below.
	if round.IsActive == nil {
		return nil, fmt.Errorf("live battle response is missing round status")
	}
	if !*round.IsActive {
		return &data, nil
	}

	// Pointers distinguish a genuine zero from a missing API field.
	if round.RoundID == "" ||
		round.AttackerDamages == nil ||
		round.DefenderDamages == nil ||
		round.AttackerPoints == nil ||
		round.DefenderPoints == nil {
		return nil, fmt.Errorf("live battle response is missing round statistics")
	}

	// Reject negative damage or scores rather than presenting invalid statistics.
	if *round.AttackerDamages < 0 ||
		*round.DefenderDamages < 0 ||
		*round.AttackerPoints < 0 ||
		*round.DefenderPoints < 0 {
		return nil, fmt.Errorf("live battle response contains negative statistics")
	}

	return &data, nil
}

// appendBattleRoundReport extends the existing embed with a live round snapshot.
// A failed live lookup leaves the base report intact and adds an availability notice.
func appendBattleRoundReport(
	ctx context.Context,
	api *warEraClient,
	battleID string,
	report *discordgo.MessageEmbed,
	attackerName, defenderName string,
) {
	// Record request order so a slower, older lookup cannot supersede a newer reading.
	requestedAt := time.Now()
	live, err := api.getLiveBattleData(ctx, battleID)
	if err != nil {
		log.Printf("Could not load live round for battle %s: %v", battleID, err)
		report.Description += "\nLive round details are temporarily unavailable."
		return
	}

	// Timestamp the completed live lookup and use the same time to assess the next tick.
	observedAt := time.Now()
	now := observedAt.UTC()
	report.Timestamp = now.Format(time.RFC3339)

	// The battle might finish between the metadata and live-data requests.
	if !*live.Battle.IsActive {
		report.Description = "Battle status · Ended\n" +
			"The battle ended while this report was loading. " +
			"Run the command again to refresh the final round wins."
		return
	}

	round := live.Round
	// There may be a gap between rounds; stop before dereferencing round statistics.
	if round == nil || !*round.IsActive {
		report.Description += "\nNo active round is available in this snapshot."
		return
	}

	// getLiveBattleData has already checked that active-round statistics are present.
	attackerDamage := *round.AttackerDamages
	defenderDamage := *round.DefenderDamages

	attackerShare := "No damage recorded"
	defenderShare := "No damage recorded"

	// Calculate each side's share only when damage exists, avoiding division by zero.
	totalDamage := float64(attackerDamage) + float64(defenderDamage)
	if totalDamage > 0 {
		attackerShare = fmt.Sprintf(
			"%.2f%%",
			100*float64(attackerDamage)/totalDamage,
		)
		defenderShare = fmt.Sprintf(
			"%.2f%%",
			100*float64(defenderDamage)/totalDamage,
		)
	}

	// Add side-by-side current-round statistics without replacing the battle summary fields.
	report.Fields = append(report.Fields,
		&discordgo.MessageEmbedField{
			Name: attackerName + " · current round",
			Value: fmt.Sprintf(
				"Damage · **%s**\nDamage share · **%s**\nScore · **%s**",
				formatBattleInteger(attackerDamage),
				attackerShare,
				formatBattleInteger(*round.AttackerPoints),
			),
			Inline: true,
		},
		&discordgo.MessageEmbedField{
			Name: defenderName + " · current round",
			Value: fmt.Sprintf(
				"Damage · **%s**\nDamage share · **%s**\nScore · **%s**",
				formatBattleInteger(defenderDamage),
				defenderShare,
				formatBattleInteger(*round.DefenderPoints),
			),
			Inline: true,
		},
	)

	// Start with the tied-damage case; moving ahead requires one more damage than the opponent.
	control := "Both sides have equal damage. Either side needs " +
		"**1 additional damage** to move ahead if the other side adds none."

	if attackerDamage != defenderDamage {
		// Identify the leader and calculate the positive damage gap for the trailing side.
		leader, trailing := attackerName, defenderName
		gap := attackerDamage - defenderDamage

		if defenderDamage > attackerDamage {
			leader, trailing = defenderName, attackerName
			gap = defenderDamage - attackerDamage
		}

		// gap+1 is the amount needed to overtake, assuming the leader deals no more damage.
		control = fmt.Sprintf(
			"**%s** leads by **%s** damage.\n"+
				"**%s** needs **%s additional damage** to move ahead, "+
				"if %s adds none.",
			leader,
			formatBattleInteger(gap),
			trailing,
			formatBattleInteger(gap+1),
			leader,
		)
	}

	report.Fields = append(report.Fields, &discordgo.MessageEmbedField{
		Name:  "Damage control",
		Value: control,
	})

	// Keep a readable fallback if the API's tick timestamp is missing or cannot be parsed.
	tickText := "Next scoring tick time is unavailable."

	if tickAt, err := time.Parse(time.RFC3339, round.NextTickAt); err == nil {
		if tickAt.After(now) {
			// Discord renders these as a viewer-local clock time and a relative countdown.
			tickText = fmt.Sprintf(
				"<t:%d:T> · <t:%d:R>",
				tickAt.Unix(),
				tickAt.Unix(),
			)
		} else {
			tickText = "The reported tick time has passed. Request a fresh report."
		}
	}

	// Include the tick's point value only when the API supplies a positive value.
	if round.ActualTickPoints != nil && *round.ActualTickPoints > 0 {
		tickText += fmt.Sprintf(
			"\nCurrent tick value · **%s points**",
			formatBattleInteger(*round.ActualTickPoints),
		)
	}

	report.Fields = append(report.Fields, &discordgo.MessageEmbedField{
		Name:  "Scoring tick",
		Value: tickText,
	})

	// Members share a baseline for this battle and round; other rounds are tracked separately.
	comparison, note := api.battleHistory.compare(
		battleID,
		battleDamageSample{
			roundID:        round.RoundID,
			requestedAt:    requestedAt,
			observedAt:     observedAt,
			attackerDamage: attackerDamage,
			defenderDamage: defenderDamage,
		},
	)

	// Show the comparison when available, otherwise explain why a trend is not ready.
	trend := note
	if comparison != nil {
		trend = comparison.summary(attackerName, defenderName)
	}

	report.Fields = append(report.Fields, &discordgo.MessageEmbedField{
		Name:  "Recent damage trend",
		Value: trend,
	})

	// Append the projection to the same report after the active-round checks and trend field.
	// The helper skips projections for passed tick times or mismatched tick values.
	appendBattleRoundProjection(
		ctx, api, report, round, attackerName, defenderName,
	)
}

// formatBattleInteger adds comma separators to the nonnegative battle statistics used here.
func formatBattleInteger(value int64) string {
	text := strconv.FormatInt(value, 10)

	// Insert separators from right to left so each remaining insertion position stays valid.
	for position := len(text) - 3; position > 0; position -= 3 {
		text = text[:position] + "," + text[position:]
	}

	return text
}
