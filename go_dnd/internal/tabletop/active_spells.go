package tabletop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Active spells (docs/vtt/lld-dnd.md, "Casting from the sheet and active spells"): a character's cast, kept until it
// ends. A cast spends a slot (slots.go), starts the caster's concentration when it needs it, and puts its area on the
// map now, later (cast from the sheet, waiting to be placed) or never. Ending it takes its areas off the map, and its
// concentration with what that held up; the caster's concentration ending ends it. Events carry no scene, as
// characters' do: each viewer gets those of characters whose play state they see in full.

// Active spell command and event types.
const (
	SpellCast   = "spell.cast"
	SpellPlace  = "spell.place"
	SpellCancel = "spell.cancel"
	SpellEnd    = "spell.end"

	SpellStarted = "spell.started"
	SpellUpdated = "spell.updated"
	SpellEnded   = "spell.ended"
	// a spell with no duration, cast: nothing is kept but its shape until the turn moves on
	SpellCastInstant = "spell.instant"
)

// Where a cast's area is.
const (
	PlacementPlaced  = "placed"
	PlacementWaiting = "waiting"
	PlacementNone    = "none"
)

// Why an active spell ended.
const (
	EndedByCaster        = "ended"
	EndedByConcentration = "concentration"
	EndedByCancel        = "cancelled"
	// a waiting spell with no duration, placed: its shape stays until the turn moves on
	EndedByPlacing = "placed"
)

var spellCommandFields = map[string][]string{
	SpellCast: {"character_id", "spell_id", "level", "slot", "concentration", "duration_amount", "duration_unit",
		"area", "waiting", "uses", "item_id", "item_charges", "last_charge_roll"},
	SpellPlace:  {"active_spell_id", "area"},
	SpellCancel: {"active_spell_id"},
	SpellEnd:    {"active_spell_id"},
	SlotsUpdate: {"character_id", "slots_used", "pact_slots_used"},
	Rest:        {"rest", "character_ids"},
}

// the area.add fields a cast's area may carry; the kind, caster and spell are the cast's
var castAreaFields = []string{"name", "description", "cells", "shape", "caster_token_id", "follows_caster", "shown"}

// ActiveSpellRecord is an active spell as events and the state carry it (VttActiveSpell).
type ActiveSpellRecord struct {
	ID            uuid.UUID  `json:"id"`
	CharacterID   uuid.UUID  `json:"character_id"`
	SpellID       *uuid.UUID `json:"spell_id"`
	SpellName     string     `json:"spell_name"`
	Level         int16      `json:"level"`
	Slot          string     `json:"slot"`
	Concentration bool       `json:"concentration"`
	Placement     string     `json:"placement"`
	Duration      *Duration  `json:"duration,omitempty"`
	// when: the scene, and in a fight the round and whose turn it was
	CastSceneID     *uuid.UUID `json:"cast_scene_id,omitempty"`
	CastRound       *int32     `json:"cast_round,omitempty"`
	CastCombatantID *uuid.UUID `json:"cast_combatant_id,omitempty"`
	RoundsLeft      *int32     `json:"rounds_left,omitempty"`
	// in a fight: the start of its caster's turn it ends at (clock.go)
	Deadline *Deadline   `json:"deadline,omitempty"`
	AreaIDs  []uuid.UUID `json:"area_ids"`
	CastAt   time.Time   `json:"cast_at"`
}

func activeSpellRecord(row db.DndVttActiveSpellView, areaIDs []uuid.UUID) ActiveSpellRecord {
	out := ActiveSpellRecord{ID: row.ID, CharacterID: row.CharacterID, SpellID: row.SpellID, SpellName: row.SpellName,
		Level: row.Level, Slot: row.Slot, Concentration: row.Concentration, Placement: row.Placement,
		CastSceneID: row.CastSceneID, CastRound: row.CastRound, CastCombatantID: row.CastCombatantID,
		RoundsLeft: row.RoundsLeft, AreaIDs: areaIDs, CastAt: row.CreatedAt.Time.UTC()}
	if out.AreaIDs == nil {
		out.AreaIDs = []uuid.UUID{}
	}
	out.Duration, out.Deadline = spellDuration(row), spellDeadline(row)
	return out
}

type (
	activeSpellPayload struct {
		Spell ActiveSpellRecord `json:"spell"`
	}
	activeSpellEndedPayload struct {
		ActiveSpellID uuid.UUID `json:"active_spell_id"`
		CharacterID   uuid.UUID `json:"character_id"`
		SpellName     string    `json:"spell_name"`
		Reason        string    `json:"reason"`
	}
)

// spellEvent is an active spell's event for v: only who sees its caster's play state in full gets it.
func (v *Viewer) spellEvent(e Event) bool {
	var p struct {
		Spell       *ActiveSpellRecord `json:"spell"`
		CharacterID uuid.UUID          `json:"character_id"`
	}
	if json.Unmarshal(e.Payload, &p) != nil {
		return false
	}
	caster := p.CharacterID
	if p.Spell != nil {
		caster = p.Spell.CharacterID
	}
	return v.fullHealth(caster)
}

// campaignEvent logs an event with no scene: a character's, sent wherever its viewers are.
func (c *command) campaignEvent(typ string, payload any) (Event, error) {
	return appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, draft{typ: typ, audience: AudienceAll,
		payload: payload})
}

// castActiveSpell is spell.cast: character_id casts spell_id at level, spending slot; a spell the catalog says needs
// concentration starts it (ending the one before); area puts its area on this scene now, waiting leaves it to place
// later, neither casts it without the map.
func (c *command) castActiveSpell() ([]Event, error) {
	var casterID, spellID uuid.UUID
	if present, err := c.f.decode("character_id", &casterID, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("character_id: field required"))
	}
	if present, err := c.f.decode("spell_id", &spellID, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("spell_id: field required"))
	}
	t, err := c.slotTarget(casterID)
	if err != nil {
		return nil, err
	}
	spell, err := c.q.CatalogSpellForCast(c.ctx, spellID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.Unprocessable("spell_id: no such spell")
	}
	if err != nil {
		return nil, err
	}
	level := int(spell.Level)
	if _, err := c.f.decode("level", &level, false); err != nil {
		return nil, err
	}
	if level < int(spell.Level) || level > 9 || (spell.Level == 0 && level != 0) {
		return nil, httpx.Unprocessable("level: %d to 9 for %s", spell.Level, spell.Name)
	}
	slot := SlotSpell
	if level == 0 {
		slot = SlotNone
	}
	if _, err := c.f.decode("slot", &slot, false); err != nil {
		return nil, err
	}
	if err := c.castFromItem(casterID, &slot); err != nil {
		return nil, err
	}
	if slot == SlotNone && level > 0 && !c.viewer.DM() && c.table.CastWithoutSlot == CastWithoutSlotDMs {
		return nil, httpx.Forbidden("only the DMs cast without a slot at this table")
	}
	// the request's concentration is ignored: the catalog's says
	concentration, waiting := spell.IsConcentration, false
	if _, err := c.f.decode("waiting", &waiting, false); err != nil {
		return nil, err
	}
	duration, err := c.f.readDuration()
	if err != nil {
		return nil, err
	}
	area, err := c.castArea()
	if err != nil {
		return nil, err
	}
	if area != nil && waiting {
		return nil, httpx.Unprocessable("area or waiting, not both")
	}
	var stats *CharacterStats
	if c.stats != nil {
		s, err := c.stats(c.ctx, casterID)
		if err != nil {
			return nil, err
		}
		stats = &s
	}
	after, err := spend(t.state, stats, slot, level)
	if err != nil {
		return nil, err
	}
	var events []Event
	if concentration {
		// the caster's concentration before goes, with its spells and what it held up
		ended, err := c.endConcentrationSpells(casterID)
		if err != nil {
			return nil, err
		}
		held, err := c.endConcentration(casterID, nil)
		if err != nil {
			return nil, err
		}
		events = append(append(events, ended...), held...)
		if err := c.q.RemoveStrayConcentration(c.ctx, db.RemoveStrayConcentrationParams{CharacterID: casterID,
			CampaignID: c.scene.CampaignID}); err != nil {
			return nil, err
		}
		if t, err = c.reload(t); err != nil {
			return nil, err
		}
		if after, err = spend(t.state, stats, slot, level); err != nil {
			return nil, err
		}
		after.ConcentratingOn = &spell.Name
		after.ConcentrationSaveDC = nil // a new concentration: the old one's save is moot
	}
	if slot != SlotNone || concentration {
		e, err := c.save(t, after)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	marked, err := c.castUses(t, spellID)
	if err != nil {
		return nil, err
	}
	events = append(events, marked...)
	if err := c.logCast(casterID, spell.Name, level, slot); err != nil {
		return nil, err
	}
	if instantaneous(spell.DurationKind) && !concentration && !waiting {
		return c.castInstant(spell.Name, casterID, &spellID, level, slot, area, events)
	}
	placement := PlacementNone
	switch {
	case area != nil:
		placement = PlacementPlaced
	case waiting:
		placement = PlacementWaiting
	}
	var raw []byte
	if duration != nil {
		if raw, err = json.Marshal(duration); err != nil {
			return nil, err
		}
	}
	row, err := c.startActiveSpell(db.AddActiveSpellParams{CampaignID: c.scene.CampaignID, CharacterID: casterID,
		SpellID: &spellID, SpellName: spell.Name, Level: int16(level), Slot: slot, Concentration: concentration,
		Placement: placement, Duration: raw, By: c.userID})
	if err != nil {
		return nil, err
	}
	var areaIDs []uuid.UUID
	if area != nil {
		e, id, err := c.placeArea(row, area, false)
		if err != nil {
			return nil, err
		}
		events, areaIDs = append(events, e), []uuid.UUID{id}
	}
	e, err := c.campaignEvent(SpellStarted, activeSpellPayload{Spell: activeSpellRecord(row, areaIDs)})
	return append(events, e), err
}

// startActiveSpell adds an active spell cast now: on this scene (none behind the curtain), in a fight its round and
// whose turn, its clock started.
func (c *command) startActiveSpell(params db.AddActiveSpellParams) (db.DndVttActiveSpellView, error) {
	if c.scene.ID != uuid.Nil {
		sceneID := c.scene.ID
		params.CastSceneID = &sceneID
	}
	if f, err := c.loadFight(); err != nil {
		return db.DndVttActiveSpellView{}, err
	} else if f != nil {
		round := f.encounter.Round
		params.CastRound, params.CastCombatantID = &round, f.encounter.TurnCombatantID
	}
	id, err := c.q.AddActiveSpell(c.ctx, params)
	if err != nil {
		return db.DndVttActiveSpellView{}, err
	}
	row, err := c.q.ActiveSpell(c.ctx, db.ActiveSpellParams{ID: id, CampaignID: params.CampaignID})
	if err != nil {
		return db.DndVttActiveSpellView{}, err
	}
	return c.clockOnCast(row)
}

// activeSpell is the campaign's active spell active_spell_id names, of a caster the caller may change; else a 404.
func (c *command) activeSpell() (db.DndVttActiveSpellView, error) {
	var id uuid.UUID
	if present, err := c.f.decode("active_spell_id", &id, false); err != nil || !present {
		return db.DndVttActiveSpellView{}, firstErr(err, httpx.Unprocessable("active_spell_id: field required"))
	}
	row, err := c.q.ActiveSpell(c.ctx, db.ActiveSpellParams{ID: id, CampaignID: c.scene.CampaignID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !c.viewer.fullHealth(row.CharacterID)) {
		return db.DndVttActiveSpellView{}, httpx.NotFound("Active spell %s not found", id)
	}
	return row, err
}

// placeSpell is spell.place: a cast waiting to be placed (from the sheet) gets its area, on this scene.
func (c *command) placeSpell() ([]Event, error) {
	row, err := c.activeSpell()
	if err != nil {
		return nil, err
	}
	if row.Placement != PlacementWaiting {
		return nil, httpx.Conflict("%s isn't waiting to be placed", row.SpellName)
	}
	area, err := c.castArea()
	if err != nil || area == nil {
		return nil, firstErr(err, httpx.Unprocessable("area: field required"))
	}
	if instant, err := c.instantSpell(row.SpellID); err != nil {
		return nil, err
	} else if instant {
		return c.placeInstant(row, area)
	}
	added, areaID, err := c.placeArea(row, area, false)
	if err != nil {
		return nil, err
	}
	if _, err := c.q.PlaceActiveSpell(c.ctx, db.PlaceActiveSpellParams{ID: row.ID, CampaignID: row.CampaignID, By: c.userID}); err != nil {
		return nil, err
	}
	placed, err := c.q.ActiveSpell(c.ctx, db.ActiveSpellParams{ID: row.ID, CampaignID: row.CampaignID})
	if err != nil {
		return nil, err
	}
	e, err := c.campaignEvent(SpellUpdated, activeSpellPayload{Spell: activeSpellRecord(placed, []uuid.UUID{areaID})})
	return []Event{added, e}, err
}

// cancelSpell is spell.cancel: a cast waiting to be placed is taken back, its slot given back and the concentration
// it started ended.
func (c *command) cancelSpell() ([]Event, error) {
	row, err := c.activeSpell()
	if err != nil {
		return nil, err
	}
	if row.Placement != PlacementWaiting {
		return nil, httpx.Conflict("%s has been cast: end it instead", row.SpellName)
	}
	t, err := c.reload(target{characterID: &row.CharacterID})
	if err != nil {
		return nil, err
	}
	var events []Event
	if after := refund(t.state, row.Slot, int(row.Level)); !slices.Equal(after.SlotsUsed, t.state.SlotsUsed) ||
		after.PactSlotsUsed != t.state.PactSlotsUsed {
		e, err := c.save(t, after)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	if err := c.logCalledOff(row.CharacterID, row.SpellName); err != nil {
		return nil, err
	}
	ended, err := c.endSpells([]db.DndVttActiveSpellView{row}, EndedByCancel)
	return append(events, ended...), err
}

// endSpell is spell.end: the spell ends, its areas go, and its concentration with what it held up.
func (c *command) endSpell() ([]Event, error) {
	row, err := c.activeSpell()
	if err != nil {
		return nil, err
	}
	return c.endSpells([]db.DndVttActiveSpellView{row}, EndedByCaster)
}

// endSpells ends these active spells: their areas off the map (on whatever scene), and for one held up by its
// caster's concentration on it, that concentration and what it held up. A spell.ended each, with why.
func (c *command) endSpells(rows []db.DndVttActiveSpellView, reason string) ([]Event, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	areas, err := c.q.ActiveSpellAreas(c.ctx, db.ActiveSpellAreasParams{Ids: ids, CampaignID: c.scene.CampaignID})
	if err != nil {
		return nil, err
	}
	var events []Event
	scenes := map[uuid.UUID]*command{c.scene.ID: c}
	for _, area := range areas {
		on := scenes[area.SceneID]
		if on == nil {
			scene, err := c.q.Scene(c.ctx, area.SceneID)
			if err != nil {
				return nil, err
			}
			if on, err = newCommand(c.ctx, c.q, c.who, c.st, scene, c.userID, c.commandID, fields{}, c.stats); err != nil {
				return nil, err
			}
			scenes[area.SceneID] = on
		}
		e, err := on.dropArea(area)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	for _, row := range rows {
		if err := c.q.RemoveActiveSpell(c.ctx, db.RemoveActiveSpellParams{ID: row.ID, CampaignID: row.CampaignID}); err != nil {
			return nil, err
		}
		if c.endedSpells != nil {
			*c.endedSpells = append(*c.endedSpells, endedSpellOf(row))
		}
		e, err := c.campaignEvent(SpellEnded, activeSpellEndedPayload{ActiveSpellID: row.ID,
			CharacterID: row.CharacterID, SpellName: row.SpellName, Reason: reason})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
		if !row.Concentration || reason == EndedByConcentration {
			continue
		}
		ended, err := c.concentrationOnEnds(row)
		if err != nil {
			return nil, err
		}
		events = append(events, ended...)
	}
	return events, nil
}

// endedSpellOf is an active spell as a turn's record of it keeps it.
func endedSpellOf(row db.DndVttActiveSpellView) endedSpell {
	return endedSpell{ID: row.ID, CharacterID: row.CharacterID, SpellID: row.SpellID, SpellName: row.SpellName,
		Level: row.Level, Slot: row.Slot, Concentration: row.Concentration, Placement: row.Placement,
		Duration: row.Duration, CastSceneID: row.CastSceneID, CastRound: row.CastRound,
		CastCombatantID: row.CastCombatantID, RoundsLeft: row.RoundsLeft, Deadline: row.Deadline}
}

// concentrationOnEnds: row was the caster's concentration, so what it held up ends.
func (c *command) concentrationOnEnds(row db.DndVttActiveSpellView) ([]Event, error) {
	events, err := c.endConcentration(row.CharacterID, nil)
	if err != nil {
		return nil, err
	}
	ev, err := c.setConcentration(row.CharacterID, nil)
	return append(events, ev), err
}

// endConcentrationSpells ends the caster's concentration's active spell. Called wherever its concentration ends or
// changes.
func (c *command) endConcentrationSpells(caster uuid.UUID) ([]Event, error) {
	rows, err := c.q.CharacterConcentrationSpells(c.ctx, db.CharacterConcentrationSpellsParams{
		CampaignID: c.scene.CampaignID, CharacterID: caster})
	if err != nil {
		return nil, err
	}
	return c.endSpells(rows, EndedByConcentration)
}

// sceneActiveSpells are the campaign's active spells v sees (those of characters whose play state they see in
// full), with their areas, for the state.
func sceneActiveSpells(ctx context.Context, q *db.Queries, v *Viewer, campaignID uuid.UUID) ([]ActiveSpellRecord, error) {
	rows, err := q.ActiveSpells(ctx, db.ActiveSpellsParams{CampaignID: campaignID})
	if err != nil {
		return nil, err
	}
	rows = slices.DeleteFunc(rows, func(r db.DndVttActiveSpellView) bool { return !v.fullHealth(r.CharacterID) })
	out := make([]ActiveSpellRecord, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	areas, err := q.ActiveSpellAreas(ctx, db.ActiveSpellAreasParams{Ids: ids, CampaignID: campaignID})
	if err != nil {
		return nil, err
	}
	bySpell := map[uuid.UUID][]uuid.UUID{}
	for _, a := range areas {
		if a.ActiveSpellID != nil {
			bySpell[*a.ActiveSpellID] = append(bySpell[*a.ActiveSpellID], a.ID)
		}
	}
	for _, r := range rows {
		out = append(out, activeSpellRecord(r, bySpell[r.ID]))
	}
	return out, nil
}
