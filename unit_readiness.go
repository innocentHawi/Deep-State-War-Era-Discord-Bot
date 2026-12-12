package main

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
)

// unitReadiness holds the officer access settings, API connections, and per-unit cache.
type unitReadiness struct {
	guildID       string
	officerRoleID string
	channelID     string
	api           *warEraClient
	store         *appwriteArtwork
	cache         sync.Map // War Era MU ID → *unitReadinessEntry
}

// unitReadinessEntry serializes requests for one unit and holds its latest snapshot.
type unitReadinessEntry struct {
	mu       sync.Mutex
	snapshot *unitReadinessSnapshot
}

// Share the roster page size with page-specific skills lookups.
const unitReadinessPageSize = 8

// unitReadinessSnapshot keeps the roster and profile results from one fetch cycle.
type unitReadinessSnapshot struct {
	observedAt time.Time
	members    []unitReadinessMember

	skillsMu    sync.Mutex                    // Protect cached skills pages and serialize their lookups.
	skillsPages map[int64][]*warEraUnitSkills // Page-local readings; nil values represent unavailable skill sheets.
	gearMu      sync.Mutex                    // Protect cached equipment pages and serialize their lookups.
	gearPages   map[int64][]*warEraUnitGear   // Equipment readings cached with this roster snapshot.
}

// checked distinguishes a successful profile lookup from an unavailable profile.
type unitReadinessMember struct {
	id      string
	player  warEraUnitPlayer
	checked bool
}

// unitReadinessCommand defines /unit readiness with registered-unit autocomplete and pagination.
func unitReadinessCommand() *discordgo.ApplicationCommand {
	// Default visibility is restricted unless command permissions are overridden in Discord.
	adminOnly := int64(0)
	return &discordgo.ApplicationCommand{
		Name:                     "unit",
		Description:              "View War Era military unit readiness",
		DefaultMemberPermissions: &adminOnly,
		Options: []*discordgo.ApplicationCommandOption{
			{
				Type:        discordgo.ApplicationCommandOptionSubCommand,
				Name:        "readiness",
				Description: "Check a registered military unit's pill status",
				Options: []*discordgo.ApplicationCommandOption{
					{
						Type:         discordgo.ApplicationCommandOptionString,
						Name:         "unit",
						Description:  "Choose a registered military unit",
						Required:     true,
						Autocomplete: true,
					},
					{
						Type:        discordgo.ApplicationCommandOptionInteger,
						Name:        "page",
						Description: "Roster page number",
						MinValue:    unitPageMinimum(),
					},
					{
						Type:        discordgo.ApplicationCommandOptionBoolean,
						Name:        "build",
						Description: "Show combat and economy skill-point allocation",
					},
					{
						Type:        discordgo.ApplicationCommandOptionBoolean,
						Name:        "gear",
						Description: "Show equipped weapons and ammunition",
					},
				},
			},
		},
	}
}

// configured requires both officer restrictions and both API connections.
func (r *unitReadiness) configured() bool {
	return r.officerRoleID != "" && r.channelID != "" && r.api != nil && r.store != nil
}

// allows requires the configured channel and officer role; Administrator alone does not bypass these checks.
func (r *unitReadiness) allows(event *discordgo.InteractionCreate) bool {
	return r.configured() &&
		event.ChannelID == r.channelID &&
		event.Member != nil &&
		slices.Contains(event.Member.Roles, r.officerRoleID)
}

// handle routes readiness requests and autocomplete while keeping reports private.
func (r *unitReadiness) handle(s *discordgo.Session, event *discordgo.InteractionCreate) {
	if event.GuildID != r.guildID ||
		(event.Type != discordgo.InteractionApplicationCommand &&
			event.Type != discordgo.InteractionApplicationCommandAutocomplete) {
		return
	}

	data := event.ApplicationCommandData()
	if data.Name != "unit" || len(data.Options) != 1 || data.Options[0].Name != "readiness" {
		return
	}

	// Default to page one; autocomplete requests do not need a parsed page value.
	var unitOption *discordgo.ApplicationCommandInteractionDataOption
	page := int64(1)
	showBuild := false // Omitted build keeps HP in the regular roster view.
	showGear := false  // Omitted gear keeps the regular HP and pill view.
	for _, option := range data.Options[0].Options {
		switch option.Name {
		case "unit":
			unitOption = option
		case "page":
			if event.Type == discordgo.InteractionApplicationCommand {
				page = option.IntValue()
			}
		case "build":
			if event.Type == discordgo.InteractionApplicationCommand {
				showBuild = option.BoolValue()
			}
		case "gear":
			if event.Type == discordgo.InteractionApplicationCommand {
				showGear = option.BoolValue()
			}
		}
	}

	if event.Type == discordgo.InteractionApplicationCommandAutocomplete {
		r.suggestUnits(s, event, unitOption)
		return
	}

	// Defer valid requests before network work; send access or missing-input errors immediately.
	response := &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{Flags: discordgo.MessageFlagsEphemeral},
	}
	if !r.allows(event) || unitOption == nil {
		response.Type = discordgo.InteractionResponseChannelMessageWithSource
		response.Data.Content = "Choose a registered MU from the configured officer channel using the officer role."
	}
	if err := s.InteractionRespond(event.Interaction, response); err != nil {
		log.Printf("Could not acknowledge unit readiness: %v", err)
		return
	}
	if response.Type == discordgo.InteractionResponseChannelMessageWithSource {
		return
	}

	// Bound the complete readiness operation with a forty-five-second deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	reply, err := r.report(ctx, unitOption.StringValue(), page, showGear, showBuild)
	if err != nil {
		log.Printf("Unit readiness failed: %v", err)
		reply = "Deep State couldn't load that unit's readiness report. Try again shortly."
	}

	// Fill in the original private reply without triggering mentions from player or unit names.
	if _, err := s.InteractionResponseEdit(event.Interaction, &discordgo.WebhookEdit{
		Content:         &reply,
		AllowedMentions: &discordgo.MessageAllowedMentions{},
	}); err != nil {
		log.Printf("Could not edit unit readiness reply: %v", err)
	}
}

// suggestUnits returns up to twenty-five matching registered units to authorized officers.
func (r *unitReadiness) suggestUnits(
	s *discordgo.Session,
	event *discordgo.InteractionCreate,
	option *discordgo.ApplicationCommandInteractionDataOption,
) {
	choices := make([]*discordgo.ApplicationCommandOptionChoice, 0, 25)
	if r.allows(event) && option != nil && option.Focused {
		// Keep the registry lookup short so autocomplete can respond promptly.
		ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		units, err := r.store.loadRegisteredUnits(ctx, r.guildID)
		cancel()
		if err != nil {
			log.Printf("Could not load unit suggestions: %v", err)
		} else {
			query := strings.ToLower(strings.TrimSpace(option.StringValue()))
			for _, unit := range units {
				if !strings.Contains(strings.ToLower(unit.Name), query) &&
					!strings.Contains(unit.ID, query) {
					continue
				}
				// Shorten the displayed name while keeping the full unit ID as the submitted value.
				name := []rune(unit.Name)
				if len(name) > 49 {
					name = append(name[:48], '…')
				}
				choices = append(choices, &discordgo.ApplicationCommandOptionChoice{
					Name:  string(name),
					Value: unit.ID,
				})
				if len(choices) == 25 {
					break
				}
			}
		}
	}

	// Send an empty choice list when access is denied or the registry cannot be read.
	if err := s.InteractionRespond(event.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionApplicationCommandAutocompleteResult,
		Data: &discordgo.InteractionResponseData{Choices: choices},
	}); err != nil {
		log.Printf("Could not send unit suggestions: %v", err)
	}
}

// report rechecks registration because autocomplete does not prevent manually typed values.
func (r *unitReadiness) report(ctx context.Context, unitID string, page int64, showGear bool, showBuild bool) (string, error) {
	units, err := r.store.loadRegisteredUnits(ctx, r.guildID)
	if err != nil {
		return "", err
	}
	index := slices.IndexFunc(units, func(unit registeredUnit) bool {
		return unit.ID == unitID
	})
	if index < 0 {
		return "Choose an MU from the suggestions. An administrator can register one with `/deepstate unit add`.", nil
	}

	unit := units[index]
	snapshot, err := r.readSnapshot(ctx, unit.ID)
	if err != nil {
		return "", err
	}
	// Gear is an alternative page view and reuses the same roster snapshot and equipment cache.
	if showGear {
		return snapshot.gearReport(ctx, r.api, unit.Name, page), nil
	}
	// Reuse the same skills page for HP or build details, then classify effects at rendering time.
	skills := snapshot.readSkillsPage(ctx, r.api, page)
	return formatUnitReadiness(unit.Name, snapshot, page, time.Now(), skills, showBuild), nil
}

// readSnapshot shares a per-unit fetch and reuses snapshots younger than two minutes.
func (r *unitReadiness) readSnapshot(ctx context.Context, unitID string) (*unitReadinessSnapshot, error) {
	value, _ := r.cache.LoadOrStore(unitID, &unitReadinessEntry{})
	entry := value.(*unitReadinessEntry)

	// Requests for the same MU share one fetch. Other MUs use their own entries.
	entry.mu.Lock()
	defer entry.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if entry.snapshot != nil && time.Since(entry.snapshot.observedAt) < 2*time.Minute {
		return entry.snapshot, nil
	}

	unit, err := r.api.getUnit(ctx, unitID)
	if err != nil {
		return nil, err
	}

	// Preserve roster order and leave unsuccessful profile lookups marked unchecked.
	snapshot := &unitReadinessSnapshot{
		observedAt: time.Now(),
		members:    make([]unitReadinessMember, len(unit.Members)),
	}
	for i, id := range unit.Members {
		snapshot.members[i].id = id
	}

	// Queue each member index once so workers write to separate slice elements.
	jobs := make(chan int, len(snapshot.members))
	for i := range snapshot.members {
		jobs <- i
	}
	close(jobs)

	// Fetch at most four profiles concurrently, stopping workers when the context is canceled.
	var workers sync.WaitGroup
	for range min(4, len(snapshot.members)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				member := &snapshot.members[i]
				player, err := r.api.getUnitPlayer(ctx, member.id)
				if err != nil || player.ID != member.id {
					continue
				}
				member.player = warEraUnitPlayer{
					ID:       player.ID,
					Username: player.Username,
					Buffs:    player.Buffs,
				}
				member.checked = true
			}
		}()
	}
	workers.Wait()

	// Publish only after workers finish; partial results are cached with unchecked members intact.
	entry.snapshot = snapshot
	return snapshot, nil
}

// readSkillsPage fetches and caches skills only for members on the requested roster page.
func (snapshot *unitReadinessSnapshot) readSkillsPage(
	ctx context.Context,
	api *warEraClient,
	page int64,
) []*warEraUnitSkills {
	// Validate the page before calculating slice boundaries.
	pages := max(1, (len(snapshot.members)+unitReadinessPageSize-1)/unitReadinessPageSize)
	if page < 1 || page > int64(pages) {
		return nil
	}

	// Hold the lock through fetching so concurrent requests reuse the same cached readings.
	snapshot.skillsMu.Lock()
	defer snapshot.skillsMu.Unlock()

	if readings, exists := snapshot.skillsPages[page]; exists {
		return readings
	}

	start := (int(page) - 1) * unitReadinessPageSize
	end := min(start+unitReadinessPageSize, len(snapshot.members))
	members := snapshot.members[start:end]
	readings := make([]*warEraUnitSkills, len(members))
	if ctx.Err() != nil {
		return readings
	}

	// Give all skills requests for this page a shared ten-second deadline.
	healthCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var workers sync.WaitGroup
	var logFailure sync.Once
	workerCount := min(4, len(members))
	for worker := range workerCount {
		workers.Add(1)
		go func(offset int) {
			defer workers.Done()
			// Each worker handles separate page indexes, preserving roster order without overlapping writes.
			for i := offset; i < len(members) && healthCtx.Err() == nil; i += workerCount {
				sheet, err := api.getUnitPlayerSkills(healthCtx, members[i].id)
				if err != nil {
					// Log only the first lookup error for this page; failed readings remain nil.
					logFailure.Do(func() {
						log.Printf("Unit readiness skills lookup failed on page %d: %v", page, err)
					})
					continue
				}
				readings[i] = sheet
			}
		}(worker)
	}
	workers.Wait()

	// Initialize lazily and cache the completed page, including unavailable readings.
	if snapshot.skillsPages == nil {
		snapshot.skillsPages = make(map[int64][]*warEraUnitSkills)
	}
	snapshot.skillsPages[page] = readings
	return readings
}

// formatUnitReadiness summarizes the full roster and displays eight members on the requested page.
func formatUnitReadiness(
	unitName string,
	snapshot *unitReadinessSnapshot,
	page int64,
	now time.Time,
	skills []*warEraUnitSkills,
	showBuild bool,
) string {
	// Keep one page for an empty roster and reject invalid page numbers before slicing.
	pages := max(1, (len(snapshot.members)+unitReadinessPageSize-1)/unitReadinessPageSize)
	if page < 1 || page > int64(pages) {
		return fmt.Sprintf("Choose a page from 1 to %d for this MU.", pages)
	}

	start := (int(page) - 1) * unitReadinessPageSize
	end := min(start+unitReadinessPageSize, len(snapshot.members))
	checked := 0
	counts := make(map[string]int)
	var rows strings.Builder

	for i, member := range snapshot.members {
		// Unchecked profiles remain Unknown and use the player ID as their displayed name.
		name := member.id
		status := "Unknown"
		var expiry time.Time
		if member.checked {
			checked++
			if member.player.Username != "" {
				name = member.player.Username
			}
			status, expiry = member.player.pillStatus(now)
		}
		counts[status]++

		// Count every member, but render rows only for the current page.
		if i >= start && i < end {
			fmt.Fprintf(&rows, "\n• %s · %s", displayRegisteredUnitName(name), status)
			if !expiry.IsZero() {
				fmt.Fprintf(&rows, " ends <t:%d:R>", expiry.Unix())
			}
			// Page-local skill sheets support either a validated build split or current HP.
			// Both methods safely handle a nil sheet from a failed lookup.
			sheet := skills[i-start]
			if showBuild {
				fmt.Fprintf(&rows, " · %s", sheet.buildSummary())
			} else if hp := sheet.currentHP(); hp != nil {
				// Round HP to one decimal place and omit .0 for whole-number displays.
				displayHP := strings.TrimSuffix(fmt.Sprintf("%.1f", *hp), ".0")
				fmt.Fprintf(&rows, " · %s HP", displayHP)
			} else {
				rows.WriteString(" · HP unknown")
			}
		}
	}

	return fmt.Sprintf(
		"**%s readiness**\n%d/%d profiles checked · Roster fetched <t:%d:R>\n"+
			"Pill buff **%d** · Pill debuff **%d** · No effect reported **%d** · Unknown **%d**\n"+
			"**Roster · Page %d/%d**%s",
		displayRegisteredUnitName(unitName), checked, len(snapshot.members), snapshot.observedAt.Unix(),
		counts["Pill buff"], counts["Pill debuff"], counts["No effect reported"], counts["Unknown"],
		page, pages, rows.String(),
	)
}
