package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// warEraUnit maps a military unit's identity, name, and member IDs from the API response.
type warEraUnit struct {
	ID      string   `json:"_id"`
	Name    string   `json:"name"`
	Members []string `json:"members"`
}

// warEraUnitPlayer holds the player details needed for unit lookups.
// RawMessage preserves the distinction between missing buffs, explicit null, and an object.
type warEraUnitPlayer struct {
	ID       string          `json:"_id"`
	Username string          `json:"username"`
	Buffs    json.RawMessage `json:"buffs"`
}

// getUnit fetches a unit roster using the existing API client's request handling.
func (api *warEraClient) getUnit(ctx context.Context, id string) (warEraUnit, error) {
	var unit warEraUnit
	if err := api.get(ctx, "mu.getById", map[string]string{"muId": id}, &unit); err != nil {
		return warEraUnit{}, err
	}
	// Require the requested unit, a name, and a member list; an empty list is valid.
	if unit.ID != id || unit.Name == "" || unit.Members == nil {
		return warEraUnit{}, fmt.Errorf("War Era returned an incomplete unit roster")
	}
	return unit, nil
}

// getUnitPlayer fetches a lightweight player profile without interpreting its buff data.
func (api *warEraClient) getUnitPlayer(
	ctx context.Context, id string,
) (warEraUnitPlayer, error) {
	var player warEraUnitPlayer
	if err := api.get(ctx, "user.getUserLite", map[string]string{"userId": id}, &player); err != nil {
		return warEraUnitPlayer{}, err
	}
	// Verify the profile belongs to the requested player and includes a username.
	if player.ID != id || player.Username == "" {
		return warEraUnitPlayer{}, fmt.Errorf("War Era returned an incomplete player profile")
	}
	return player, nil
}

// pillStatus classifies the reported pill effect and returns its expiry when active.
// Pass the current rendering time, even for cached profiles, so expired effects are not shown as active.
func (player warEraUnitPlayer) pillStatus(now time.Time) (string, time.Time) {
	raw := player.Buffs
	// Missing or explicit null data means no effect was reported, not a confirmed inactive phase.
	if len(raw) == 0 || string(raw) == "null" {
		return "No effect reported", time.Time{}
	}

	var effects struct {
		BuffCodes   []string  `json:"buffCodes"`
		BuffEndAt   time.Time `json:"buffEndAt"`
		DebuffCodes []string  `json:"debuffCodes"`
		DebuffEndAt time.Time `json:"debuffEndAt"`
	}
	if err := json.Unmarshal(raw, &effects); err != nil {
		return "Unknown", time.Time{}
	}

	// Match War Era's pill code and require an expiry strictly later than the rendering time.
	hasBuff := slices.Contains(effects.BuffCodes, "cocain")
	hasDebuff := slices.Contains(effects.DebuffCodes, "cocain")
	buffActive := hasBuff && effects.BuffEndAt.After(now)
	debuffActive := hasDebuff && effects.DebuffEndAt.After(now)

	switch {
	case buffActive && debuffActive:
		// Conflicting active phases cannot be classified reliably.
		return "Unknown", time.Time{}
	case buffActive && (!hasDebuff || !effects.DebuffEndAt.IsZero()):
		// A reported opposite phase needs a timestamp so its inactivity can be established.
		return "Pill buff", effects.BuffEndAt
	case debuffActive && (!hasBuff || !effects.BuffEndAt.IsZero()):
		return "Pill debuff", effects.DebuffEndAt
	default:
		// Expired or incomplete snapshots stay unknown until a fresh lookup clarifies the phase.
		return "Unknown", time.Time{}
	}
}

// warEraUnitSkills preserves individual skill payloads for health and build-summary decoding.
// The spent-points pointer distinguishes a missing total from a reported zero.
type warEraUnitSkills struct {
	Skills   map[string]json.RawMessage `json:"skills"`
	Leveling struct {
		SpentSkillPoints *int `json:"spentSkillPoints"`
	} `json:"leveling"`
}

// getUnitPlayerSkills retrieves the complete skills response using the shared API client.
func (api *warEraClient) getUnitPlayerSkills(ctx context.Context, id string) (*warEraUnitSkills, error) {
	var result warEraUnitSkills
	if err := api.get(ctx, "user.getUserSkills", map[string]string{"userId": id}, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// currentHP returns nil for missing, malformed, or negative health while preserving valid zero HP.
func (sheet *warEraUnitSkills) currentHP() *float64 {
	if sheet == nil {
		return nil
	}

	var health struct {
		CurrentBarValue *float64 `json:"currentBarValue"`
	}
	if err := json.Unmarshal(sheet.Skills["health"], &health); err != nil {
		return nil
	}
	if health.CurrentBarValue != nil && *health.CurrentBarValue < 0 {
		return nil
	}
	return health.CurrentBarValue
}

// buildSummary groups reconstructed skill points only when they match the API's spent total.
func (sheet *warEraUnitSkills) buildSummary() string {
	const unavailable = "Skill split unavailable"
	if sheet == nil || sheet.Leveling.SpentSkillPoints == nil {
		return unavailable
	}

	var combat, economy, other, reportedLevels int
	for name, raw := range sheet.Skills {
		var skill struct {
			Level *int `json:"level"`
		}
		// Ignore entries without a decodable level; the final total check guards the summary.
		if err := json.Unmarshal(raw, &skill); err != nil || skill.Level == nil {
			continue
		}

		level := *skill.Level
		if level < 0 {
			return unavailable
		}
		reportedLevels++
		// Reconstruct cumulative points as 1 + 2 + ... + level.
		points := level * (level + 1) / 2

		// Keep unrecognized skills in Other rather than silently excluding their points.
		switch name {
		case "health", "hunger", "attack", "precision",
			"criticalChance", "criticalDamages", "armor", "dodge":
			combat += points
		case "energy", "companies", "production", "management",
			"leadership", "entrepreneurship":
			economy += points
		default:
			other += points
		}
	}

	// Avoid displaying a split when no levels were reported or the reconstructed total disagrees.
	if reportedLevels == 0 || combat+economy+other != *sheet.Leveling.SpentSkillPoints {
		return unavailable
	}

	return fmt.Sprintf("Combat %d pts · Economy %d pts · Other %d pts", combat, economy, other)
}
