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

// getUnitPlayerHP retrieves the player's reported current health using the shared API client.
func (api *warEraClient) getUnitPlayerHP(ctx context.Context, id string) (*float64, error) {
	// A pointer distinguishes a missing health value from a reported zero HP.
	var result struct {
		Skills struct {
			Health struct {
				CurrentBarValue *float64 `json:"currentBarValue"`
			} `json:"health"`
		} `json:"skills"`
	}

	if err := api.get(ctx, "user.getUserSkills", map[string]string{"userId": id}, &result); err != nil {
		return nil, err
	}

	// Reject negative health; a missing value remains nil without inventing a replacement.
	hp := result.Skills.Health.CurrentBarValue
	if hp != nil && *hp < 0 {
		return nil, fmt.Errorf("War Era returned negative health")
	}
	return hp, nil
}
