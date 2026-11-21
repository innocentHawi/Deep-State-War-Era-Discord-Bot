package main

import (
	"context"
	"fmt"
	"time"

	"github.com/bwmarrin/discordgo"
)

// War Era's scoring cadence. The game configuration supplies the score
// target and tick tiers, while the live response supplies the next tick.
const warEraScoringInterval = 2 * time.Minute

type warEraRoundScoring struct {
	PointsToWin int64           `json:"pointsToWinRound"`
	TickPoints  map[int64]int64 `json:"tickPoints"`
}

func (rules warEraRoundScoring) pointsAt(combinedScore int64) int64 {
	var bestThreshold int64 = -1
	var points int64

	for threshold, value := range rules.TickPoints {
		// The first tier is keyed as 1 in the API and also applies at 0–0.
		if threshold == 1 {
			threshold = 0
		}
		if threshold <= combinedScore && threshold > bestThreshold {
			bestThreshold = threshold
			points = value
		}
	}
	return points
}

func (rules warEraRoundScoring) sweepFinish(
	score, opposingScore int64,
	nextTick time.Time,
) (time.Time, bool) {
	if rules.PointsToWin <= 0 ||
		score < 0 || opposingScore < 0 ||
		score >= rules.PointsToWin || opposingScore >= rules.PointsToWin {
		return time.Time{}, false
	}

	tickAt := nextTick
	// Bound the simulation in case the API returns unexpected rules.
	for ticks := 0; ticks < 2_000; ticks++ {
		points := rules.pointsAt(score + opposingScore)
		if points <= 0 {
			return time.Time{}, false
		}
		if points >= rules.PointsToWin-score {
			return tickAt, true
		}

		score += points
		tickAt = tickAt.Add(warEraScoringInterval)
	}
	return time.Time{}, false
}

func appendBattleRoundProjection(
	ctx context.Context,
	api *warEraClient,
	report *discordgo.MessageEmbed,
	round *warEraLiveRound,
	attackerName, defenderName string,
) {
	nextTick, err := time.Parse(time.RFC3339, round.NextTickAt)
	if err != nil || !nextTick.After(time.Now()) {
		return
	}
	if round.ActualTickPoints == nil || *round.ActualTickPoints <= 0 {
		return
	}

	configCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	var config struct {
		Battle warEraRoundScoring `json:"battle"`
	}
	if err := api.get(configCtx, "gameConfig.getGameConfig", struct{}{}, &config); err != nil {
		return
	}

	rules := config.Battle
	attackerScore := *round.AttackerPoints
	defenderScore := *round.DefenderPoints

	// Only project when the configured tier matches this live snapshot.
	if !nextTick.After(time.Now()) ||
		rules.pointsAt(attackerScore+defenderScore) != *round.ActualTickPoints {
		return
	}

	attackerFinish, attackerOK := rules.sweepFinish(
		attackerScore, defenderScore, nextTick,
	)
	defenderFinish, defenderOK := rules.sweepFinish(
		defenderScore, attackerScore, nextTick,
	)
	if !attackerOK || !defenderOK {
		return
	}

	report.Fields = append(report.Fields, &discordgo.MessageEmbedField{
		Name: "Round finish scenarios",
		Value: fmt.Sprintf(
			"First to **%d terrain points** wins the round.\n"+
				"If **%s** takes every remaining tick · <t:%d:t> (<t:%d:R>)\n"+
				"If **%s** takes every remaining tick · <t:%d:t> (<t:%d:R>)",
			rules.PointsToWin,
			attackerName, attackerFinish.Unix(), attackerFinish.Unix(),
			defenderName, defenderFinish.Unix(), defenderFinish.Unix(),
		),
	})
}
