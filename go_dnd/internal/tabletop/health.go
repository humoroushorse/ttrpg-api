package tabletop

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// What's going on with a character or a marker in play: hit points, armor class, effects (effects.go),
// exhaustion, death saves, concentration. A character's is on character_state (the same in every scene),
// a marker's on its token. Each viewer sees only some of it:
//   - hit points in numbers: the DMs and whoever may edit the character (a marker's: the DMs and whoever
//     may edit its controlling character, for a summon); other players a cue (healthy, wounded, bloodied,
//     down), or for markers nothing when the table hides enemies' health
//   - armor class: whoever may see the character's sheet; a marker's, the DMs and its controller's editors
//   - each effect by its own visibility
// A viewer's copy changes only when what they see changes, so other players can't count the hits
// (DECISIONS.md, "Per-recipient events built on the server").

// Conditions are the 2024 rules' (exhaustion has its own level).
var Conditions = []string{"blinded", "charmed", "deafened", "frightened", "grappled", "incapacitated",
	"invisible", "paralyzed", "petrified", "poisoned", "prone", "restrained", "stunned", "unconscious"}

// Health cues: what players see of hit points they can't see in numbers.
const (
	CueHealthy  = "healthy"
	CueWounded  = "wounded"
	CueBloodied = "bloodied" // half its hit points or fewer
	CueDown     = "down"
	// a marker's, when the table hides enemies' health from players (MarkerHealth)
	CueHidden = "hidden"
)

// CharacterStats are the sheet's numbers the table shows. The characters package computes them
// (it imports this one, so main hands its function over with Table.SetCharacterStats).
type CharacterStats struct {
	ArmorClass int `json:"armor_class"`
	MaxHP      int `json:"max_hp"`
	Speed      int `json:"speed"`
	// the sheet has a walking speed (a species, or a condition setting it): a 0 is Grappled, not "unknown"
	HasSpeed          bool   `json:"-"`
	PassivePerception int    `json:"passive_perception"`
	Initiative        int    `json:"initiative"`
	Size              string `json:"size"`
	// spell slots per level (index 0 is level 1), and a warlock's pact slots and their level; none for a non-caster
	Slots         []int `json:"slots,omitempty"`
	PactSlots     int   `json:"pact_slots,omitempty"`
	PactSlotLevel int   `json:"pact_slot_level,omitempty"`
	// ability modifiers by code (str, dex, ...) and the proficiency bonus, for a roll's @DEX and @PB
	Modifiers        map[string]int `json:"-"`
	ProficiencyBonus int            `json:"-"`
	// its rules' edition (2014, 2024): the concentration save's limit
	Edition int `json:"-"`
}

// StatsFunc computes a character's sheet numbers. The caller has checked access.
type StatsFunc func(ctx context.Context, characterID uuid.UUID) (CharacterStats, error)

// PlayState is a character's or a marker's state in play, as stored. Current nil means full. A
// character's Max and ArmorClass are the sheet's, kept from the last read; a marker's are the DM's.
type PlayState struct {
	Current        *int32   `json:"hp_current"`
	Max            *int32   `json:"hp_max"`
	Temp           int32    `json:"hp_temp"`
	ArmorClass     *int32   `json:"armor_class"`
	Effects        []Effect `json:"effects"`
	Exhaustion     int16    `json:"exhaustion"`
	DeathSuccesses int16    `json:"death_successes"`
	DeathFailures  int16    `json:"death_failures"`
	// three successes: it stays at 0 hit points and rolls no more (the counts are back to 0)
	Stable bool `json:"stable,omitempty"`
	// its concentration's active spell's name: read with the state, never saved with it
	ConcentratingOn *string `json:"concentrating_on"`
	// damage while concentrating: the Constitution save waiting (save.roll), the higher of two
	ConcentrationSaveDC *int16 `json:"concentration_save_dc,omitempty"`
	// spell slots used per level (index 0 is level 1), and pact slots; a character's only
	SlotsUsed     []int16 `json:"slots_used,omitempty"`
	PactSlotsUsed int16   `json:"pact_slots_used,omitempty"`
	// limited uses used, by key (limited_uses.go); a character's only
	UsesUsed map[string]int16 `json:"uses_used,omitempty"`
}

func emptyPlay() PlayState { return PlayState{Effects: []Effect{}} }

// hp is the current hit points: Current, or Max when it's nil (full). Nil when the max isn't known.
func (p PlayState) hp() *int32 {
	switch {
	case p.Current != nil:
		return p.Current
	case p.Max != nil:
		return p.Max
	}
	return nil
}

// cue is what players who don't see the numbers see; "" while the max isn't known.
func (p PlayState) cue() string {
	hp := p.hp()
	if hp == nil || p.Max == nil {
		return ""
	}
	switch {
	case *hp <= 0:
		return CueDown
	case *hp >= *p.Max:
		return CueHealthy
	case *hp*2 <= *p.Max:
		return CueBloodied
	}
	return CueWounded
}

// DeathSaves are a downed character's, for the DMs and its editors: dead at three failures.
type DeathSaves struct {
	Successes int16 `json:"successes"`
	Failures  int16 `json:"failures"`
	Stable    bool  `json:"stable"`
	Dead      bool  `json:"dead"`
}

// Health is a token's state in play as one viewer may see it (VttTokenHealth).
type Health struct {
	Current    *int32 `json:"hp_current,omitempty"`
	Max        *int32 `json:"hp_max,omitempty"`
	Temp       *int32 `json:"hp_temp,omitempty"`
	ArmorClass *int32 `json:"armor_class,omitempty"`
	// "" while its maximum isn't known; "hidden" for a marker whose health the table keeps from players
	Cue             string      `json:"cue"`
	Effects         []Effect    `json:"effects"`
	Exhaustion      int16       `json:"exhaustion"`
	DeathSaves      *DeathSaves `json:"death_saves,omitempty"`
	ConcentratingOn *string     `json:"concentrating_on,omitempty"`
	// the Constitution save its concentration waits on, for whoever sees its hit points in numbers
	ConcentrationSaveDC *int16 `json:"concentration_save_dc,omitempty"`
	// spell slots used: for whoever sees its hit points in numbers
	SlotsUsed     []int16          `json:"slots_used,omitempty"`
	PactSlotsUsed *int16           `json:"pact_slots_used,omitempty"`
	UsesUsed      map[string]int16 `json:"uses_used,omitempty"`
}

// sight is what a viewer may see of one token's play state.
type sight struct {
	// hit points in numbers, death saves, effects only its owner sees
	full bool
	// armor class
	sheet bool
	// the DMs: effects only they see
	dm bool
	// a marker whose health the table hides from this viewer
	locked bool
}

func (p PlayState) view(s sight) Health {
	h := Health{Cue: p.cue(), Exhaustion: p.Exhaustion, ConcentratingOn: p.ConcentratingOn, Effects: []Effect{}}
	for _, e := range p.Effects {
		if e.Visibility == VisibleAll || (e.Visibility == VisibleOwner && s.full) || s.dm {
			h.Effects = append(h.Effects, e)
		}
	}
	if s.full {
		temp := p.Temp
		h.Current, h.Max, h.Temp = p.hp(), p.Max, &temp
		if h.Cue == CueDown {
			h.DeathSaves = &DeathSaves{Successes: p.DeathSuccesses, Failures: p.DeathFailures, Stable: p.Stable,
				Dead: p.dead()}
		}
		h.ConcentrationSaveDC = p.ConcentrationSaveDC
		pact := p.PactSlotsUsed
		h.SlotsUsed, h.PactSlotsUsed, h.UsesUsed = p.SlotsUsed, &pact, p.UsesUsed
	} else if s.locked && p.Max != nil {
		h.Cue = CueHidden
	}
	if s.sheet {
		h.ArmorClass = p.ArmorClass
	}
	return h
}

// fullHealth: whether the viewer sees a character's hit points in numbers.
func (v *Viewer) fullHealth(characterID uuid.UUID) bool {
	return v.DM() || v.Editable[characterID]
}

// sheetVisible: whether the viewer may see a character's sheet (and so its armor class): DMs, its
// editors, and players when the campaign shares the party's sheets (access.Character's ViewSheet).
func (v *Viewer) sheetVisible(characterID uuid.UUID) bool {
	return v.fullHealth(characterID) ||
		(v.Campaign.Role == access.Player && v.Campaign.Settings.PartySheets == access.PartySheetsFull)
}

// sightOf is what the viewer may see of a token's play state.
func (v *Viewer) sightOf(characterID, controllerID *uuid.UUID) sight {
	if characterID != nil {
		return sight{full: v.fullHealth(*characterID), sheet: v.sheetVisible(*characterID), dm: v.DM()}
	}
	full := v.DM() || (controllerID != nil && v.Editable[*controllerID])
	return sight{full: full, sheet: full, dm: v.DM(), locked: !full && v.Table.MarkerHealth == MarkerHealthHidden}
}

// loadPlayState is the character's play state, the same in or out of a campaign.
func loadPlayState(ctx context.Context, q *db.Queries, characterID uuid.UUID) (PlayState, error) {
	row, err := q.CharacterState(ctx, characterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return emptyPlay(), nil
	}
	if err != nil {
		return PlayState{}, err
	}
	return PlayState{Current: row.HpCurrent, Max: row.HpMax, Temp: row.HpTemp, ArmorClass: row.ArmorClass,
		Effects: parseEffects(row.Effects), Exhaustion: row.Exhaustion, DeathSuccesses: row.DeathSuccesses,
		DeathFailures: row.DeathFailures, Stable: row.Stable, ConcentratingOn: row.ConcentratingOn,
		ConcentrationSaveDC: row.ConcentrationSaveDc, SlotsUsed: row.SlotsUsed,
		PactSlotsUsed: row.PactSlotsUsed, UsesUsed: parseUses(row.UsesUsed)}, nil
}

// saveCharacterPlay writes the state; a concentration save waits only while it concentrates.
func saveCharacterPlay(ctx context.Context, q *db.Queries, characterID, by uuid.UUID, p PlayState) error {
	dc := p.ConcentrationSaveDC
	if p.ConcentratingOn == nil {
		dc = nil
	}
	return q.SaveCharacterState(ctx, db.SaveCharacterStateParams{CharacterID: characterID,
		HpCurrent: p.Current, HpMax: p.Max, HpTemp: p.Temp, ArmorClass: p.ArmorClass, Effects: effectsJSON(p.Effects),
		Exhaustion: p.Exhaustion, DeathSuccesses: p.DeathSuccesses, DeathFailures: p.DeathFailures, Stable: p.Stable,
		ConcentrationSaveDc: dc, SlotsUsed: slotsOrNone(p.SlotsUsed), PactSlotsUsed: p.PactSlotsUsed,
		UsesUsed: usesJSON(p.UsesUsed), By: by})
}

// parseUses reads uses_used; nil when empty (none used) or unreadable.
func parseUses(raw []byte) map[string]int16 {
	var used map[string]int16
	if len(raw) == 0 || json.Unmarshal(raw, &used) != nil || len(used) == 0 {
		return nil
	}
	return used
}

// usesJSON: the column is NOT NULL, so none used is an empty object.
func usesJSON(used map[string]int16) []byte {
	if len(used) == 0 {
		return []byte("{}")
	}
	raw, err := json.Marshal(used)
	if err != nil {
		return []byte("{}")
	}
	return raw
}

// slotsOrNone: the column is NOT NULL, so none used is an empty array.
func slotsOrNone(used []int16) []int16 {
	if used == nil {
		return []int16{}
	}
	return used
}

// markerPlay is a marker token's play state, from its columns.
func markerPlay(t db.DndVttSceneToken) PlayState {
	return PlayState{Current: t.HpCurrent, Max: t.HpMax, Temp: t.HpTemp, ArmorClass: t.ArmorClass,
		Effects: parseEffects(t.Effects)}
}

// characterUpdatedPayload is character.updated as stored: the state, and the one before, so each viewer
// is sent it only when what they see changed. Previous is a change made at the table, which health.undo
// can take back; Before is one that isn't (the sheet's numbers kept again).
type characterUpdatedPayload struct {
	CharacterID uuid.UUID  `json:"character_id"`
	State       PlayState  `json:"state"`
	Previous    *PlayState `json:"previous,omitempty"`
	Before      *PlayState `json:"before,omitempty"`
	// the concentration changed: the state before was read from the active spell already changed, so it matches
	Concentration bool `json:"concentration,omitempty"`
}

func (p characterUpdatedPayload) prior() PlayState {
	switch {
	case p.Previous != nil:
		return *p.Previous
	case p.Before != nil:
		return *p.Before
	}
	return emptyPlay()
}

// change is a health.update command's fields; nil leaves a value alone.
type change struct {
	damage, heal *int32
	// set: hp_current (null: full), hp_temp
	setCurrent bool
	current    *int32
	temp       *int32
	exhaustion *int16
	// set: death saves (characters), and stable (Stabilize)
	successes, failures *int16
	stable              *bool
	// the damage is a critical hit's: two death save failures at 0 hit points
	critical bool
}

// apply is the rules for hit points: damage takes temporary hit points first and stops at 0; healing stops at the
// maximum; a new grant of temporary hit points replaces the old. Dropping to 0 starts the death saves over; damage at
// 0 is a failure (two from a critical hit) and ends being stable; damage that leaves as much as the maximum after
// reaching 0 kills outright; any healing ends the saves, but a dead character is only brought back by health.revive.
// Damage while concentrating sets the Constitution save to roll: DC 10 or half the damage, whichever is higher (up
// to 30 under the 2024 rules), the higher of two waiting.
func (p PlayState) apply(c change, maxHP int32, edition int) (PlayState, error) {
	out := p
	out.Max = &maxHP
	before := maxHP
	if p.Current != nil {
		before = min(*p.Current, maxHP)
	}
	hp := before
	if c.setCurrent {
		hp = maxHP
		if c.current != nil {
			hp = min(max(*c.current, 0), maxHP)
		}
	}
	if c.temp != nil {
		if *c.temp < 0 {
			return p, httpx.Unprocessable("hp_temp can't be negative")
		}
		out.Temp = *c.temp
	}
	massive := false
	if c.damage != nil {
		if *c.damage < 0 {
			return p, httpx.Unprocessable("damage can't be negative")
		}
		if *c.damage > 0 && p.ConcentratingOn != nil {
			out.ConcentrationSaveDC = concentrationDC(p.ConcentrationSaveDC, *c.damage, edition)
		}
		left := *c.damage
		absorbed := min(out.Temp, left)
		out.Temp -= absorbed
		left -= absorbed
		if before == 0 && left > 0 && !p.dead() {
			failures := int16(1)
			if c.critical {
				failures = 2
			}
			out.DeathFailures, out.Stable = min(out.DeathFailures+failures, 3), false
		}
		massive = left > 0 && left-hp >= maxHP
		hp = max(hp-left, 0)
	}
	if c.heal != nil {
		if *c.heal < 0 {
			return p, httpx.Unprocessable("heal can't be negative")
		}
		hp = min(hp+*c.heal, maxHP)
	}
	if p.dead() && hp > 0 {
		return p, httpx.Conflict("dead: Revive brings it back")
	}
	// healed, or just dropped to 0: the saves start over (a failure for damage while down is kept)
	if hp > 0 || before > 0 {
		out.DeathSuccesses, out.DeathFailures, out.Stable = 0, 0, false
	}
	if massive {
		out.DeathSuccesses, out.DeathFailures, out.Stable = 0, 3, false
	}
	// full is stored as null, so it follows the maximum (a level up)
	if hp >= maxHP {
		out.Current = nil
	} else {
		out.Current = &hp
	}
	if c.exhaustion != nil {
		if *c.exhaustion < 0 || *c.exhaustion > 6 {
			return p, httpx.Unprocessable("exhaustion must be 0 to 6")
		}
		out.Exhaustion = *c.exhaustion
	}
	return out.withDeathSaves(c, hp)
}

// withDeathSaves sets the death saves by hand: the pips, and Stabilize (stable, Spare the Dying, a Medicine check).
// The third success, rolled or set, makes it stable with the counts back to 0.
func (p PlayState) withDeathSaves(c change, hp int32) (PlayState, error) {
	for _, s := range []struct {
		v   *int16
		dst *int16
	}{{c.successes, &p.DeathSuccesses}, {c.failures, &p.DeathFailures}} {
		if s.v == nil {
			continue
		}
		if *s.v < 0 || *s.v > 3 {
			return p, httpx.Unprocessable("death saves are 0 to 3")
		}
		*s.dst = *s.v
		p.Stable = false
	}
	stabilize := c.stable != nil && *c.stable
	if c.stable != nil && !*c.stable {
		p.Stable = false
	}
	if stabilize || p.DeathSuccesses >= 3 {
		if hp > 0 || p.dead() {
			return p, httpx.Conflict("only a dying character (at 0 hit points, not dead) becomes stable")
		}
		p.DeathSuccesses, p.DeathFailures, p.Stable = 0, 0, true
	}
	return p, nil
}

// dead: three death save failures at 0 hit points.
func (p PlayState) dead() bool {
	hp := p.hp()
	return p.DeathFailures >= 3 && hp != nil && *hp <= 0
}

// dying: at 0 hit points, rolling death saves (not stable, not dead).
func (p PlayState) dying() bool {
	hp := p.hp()
	return hp != nil && *hp <= 0 && !p.Stable && !p.dead()
}

// concentrationDC is the save damage calls for, or the one already waiting when that's higher.
func concentrationDC(waiting *int16, damage int32, edition int) *int16 {
	dc := max(int32(10), damage/2)
	if edition != 2014 {
		dc = min(dc, 30)
	}
	dc = min(dc, 1000)
	if waiting != nil && int32(*waiting) >= dc {
		return waiting
	}
	out := int16(dc)
	return &out
}

// revived: back from death with 1 hit point (Revivify, Raise Dead), the saves cleared. Its effects stay.
func (p PlayState) revived(maxHP int32) PlayState {
	one := int32(1)
	p.Max, p.DeathSuccesses, p.DeathFailures, p.Stable = &maxHP, 0, 0, false
	p.Current = &one
	if maxHP <= 1 {
		p.Current = nil
	}
	return p
}

func sameInt(a, b *int32) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
