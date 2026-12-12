package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// warEraUnitGear maps equipped weapon and ammunition details from the API.
// Pointers distinguish an absent weapon or attack value from a reported zero attack.
type warEraUnitGear struct {
	Weapon *struct {
		Code     string `json:"code"`
		ItemCode string `json:"itemCode"`
		Skills   struct {
			Attack *float64 `json:"attack"`
		} `json:"skills"`
	} `json:"weapon"`
	Ammo string `json:"ammo"`
}

// getUnitPlayerGear retrieves current equipment using the shared War Era client.
func (api *warEraClient) getUnitPlayerGear(ctx context.Context, id string) (*warEraUnitGear, error) {
	var gear warEraUnitGear
	if err := api.get(ctx, "inventory.fetchCurrentEquipment", map[string]string{"userId": id}, &gear); err != nil {
		return nil, err
	}
	return &gear, nil
}

// gearReport formats equipment for one roster page, using page-specific cached readings.
func (snapshot *unitReadinessSnapshot) gearReport(
	ctx context.Context,
	api *warEraClient,
	unitName string,
	page int64,
) string {
	// Validate the requested page before slicing the roster.
	pages := max(1, (len(snapshot.members)+unitReadinessPageSize-1)/unitReadinessPageSize)
	if page < 1 || page > int64(pages) {
		return fmt.Sprintf("Choose a page from 1 to %d for this MU.", pages)
	}
	if len(snapshot.members) == 0 {
		return "War Era returned an empty roster for this MU."
	}

	start := (int(page) - 1) * unitReadinessPageSize
	end := min(start+unitReadinessPageSize, len(snapshot.members))
	members := snapshot.members[start:end]
	readings := snapshot.readGearPage(ctx, api, page, members)

	var reply strings.Builder
	fmt.Fprintf(&reply, "**%s equipped gear**\n**Roster · Page %d/%d**",
		displayRegisteredUnitName(unitName), page, pages)

	for i, member := range members {
		// Fall back to the member ID when the snapshot has no successfully checked username.
		name := member.id
		if member.checked && member.player.Username != "" {
			name = member.player.Username
		}
		fmt.Fprintf(&reply, "\n• %s · %s", displayRegisteredUnitName(name), formatUnitGear(readings[i]))
	}
	return reply.String()
}

// readGearPage fetches equipment for the supplied page members and caches the results.
func (snapshot *unitReadinessSnapshot) readGearPage(
	ctx context.Context,
	api *warEraClient,
	page int64,
	members []unitReadinessMember,
) []*warEraUnitGear {
	// Serialize page lookups so concurrent requests reuse completed cache entries.
	snapshot.gearMu.Lock()
	defer snapshot.gearMu.Unlock()

	if readings, exists := snapshot.gearPages[page]; exists {
		return readings
	}

	readings := make([]*warEraUnitGear, len(members))
	if ctx.Err() != nil {
		return readings
	}

	// All equipment requests on this page share a ten-second deadline.
	gearCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var workers sync.WaitGroup
	var logFailure sync.Once
	workerCount := min(4, len(members))
	for worker := range workerCount {
		workers.Add(1)
		go func(offset int) {
			defer workers.Done()
			// Workers use separate indexes, preserving roster order without overlapping writes.
			for i := offset; i < len(members) && gearCtx.Err() == nil; i += workerCount {
				gear, err := api.getUnitPlayerGear(gearCtx, members[i].id)
				if err != nil {
					// Log only the first failure for this page; unavailable readings remain nil.
					logFailure.Do(func() {
						log.Printf("Unit readiness gear lookup failed on page %d: %v", page, err)
					})
					continue
				}
				readings[i] = gear
			}
		}(worker)
	}
	workers.Wait()

	// Initialize lazily and publish the page after every worker has finished.
	if snapshot.gearPages == nil {
		snapshot.gearPages = make(map[int64][]*warEraUnitGear)
	}
	snapshot.gearPages[page] = readings
	return readings
}

// formatUnitGear distinguishes failed lookups from successful responses with unreported fields.
func formatUnitGear(gear *warEraUnitGear) string {
	if gear == nil {
		return "Gear unavailable"
	}

	weapon := "unreported"
	attack := ""
	if gear.Weapon != nil {
		// Prefer code, falling back to itemCode when code is blank.
		code := strings.TrimSpace(gear.Weapon.Code)
		if code == "" {
			code = strings.TrimSpace(gear.Weapon.ItemCode)
		}
		if code != "" {
			weapon = displayUnitGearCode(code)
		}
		// Show reported attack rounded to one decimal place, omitting a trailing .0.
		if value := gear.Weapon.Skills.Attack; value != nil {
			attack = " · Weapon attack " + strings.TrimSuffix(fmt.Sprintf("%.1f", *value), ".0")
		}
	}

	ammo := "unreported"
	if code := strings.TrimSpace(gear.Ammo); code != "" {
		ammo = displayUnitGearCode(code)
	}

	return fmt.Sprintf("Weapon %s · Ammo %s%s", weapon, ammo, attack)
}

// displayUnitGearCode limits equipment codes to 24 runes and reuses the Markdown-safe name formatter.
func displayUnitGearCode(code string) string {
	characters := []rune(code)
	if len(characters) > 24 {
		code = string(characters[:23]) + "…"
	}
	return displayRegisteredUnitName(code)
}
