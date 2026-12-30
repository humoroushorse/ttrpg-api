package tabletop

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// A caster's concentration is its one active spell with concentration (dnd.active_spell,
// uq_dnd_active_spell_concentration); the effects it holds up point at it (Effect.ActiveSpellID).

// concentrate puts e on its source's concentration (e.ActiveSpellID): the active spell it concentrates on when e is
// that spell's, else a new one, cast at level with no slot, once the one before has ended with what it held up.
// started: a new concentration.
func (c *command) concentrate(e *Effect, level int16) ([]Event, bool, error) {
	source := *e.SourceCharacterID
	rows, err := c.q.CharacterConcentrationSpells(c.ctx, db.CharacterConcentrationSpellsParams{
		CampaignID: c.scene.CampaignID, CharacterID: source})
	if err != nil {
		return nil, false, err
	}
	if len(rows) > 0 && joinsConcentration(rows[0].SpellID, rows[0].SpellName, *e) {
		e.ActiveSpellID = &rows[0].ID
		return nil, false, nil
	}
	events, err := c.endConcentrationSpells(source)
	if err != nil {
		return nil, false, err
	}
	held, err := c.endConcentration(source, nil)
	if err != nil {
		return nil, false, err
	}
	events = append(events, held...)
	if err := c.q.RemoveStrayConcentration(c.ctx, db.RemoveStrayConcentrationParams{CharacterID: source,
		CampaignID: c.scene.CampaignID}); err != nil {
		return nil, false, err
	}
	var duration []byte
	if e.Duration != nil {
		if duration, err = json.Marshal(e.Duration); err != nil {
			return nil, false, err
		}
	}
	row, err := c.startActiveSpell(db.AddActiveSpellParams{CampaignID: c.scene.CampaignID, CharacterID: source,
		SpellID: e.SpellID, SpellName: e.Name, Level: level, Slot: SlotNone, Concentration: true,
		Placement: PlacementNone, Duration: duration, By: c.userID})
	if err != nil {
		return nil, false, err
	}
	e.ActiveSpellID = &row.ID
	ev, err := c.campaignEvent(SpellStarted, activeSpellPayload{Spell: activeSpellRecord(row, nil)})
	return append(events, ev), true, err
}

// endConcentration removes every effect the source's concentration holds up (but on the active spell keep, when
// given), from the campaign's characters and markers. Inside the table lock, so nothing is added meanwhile. The
// command's answer stays its target's.
func (c *command) endConcentration(source uuid.UUID, keep *uuid.UUID) ([]Event, error) {
	answer := c.answer
	defer func() { c.answer = answer }()
	pattern := []byte(fmt.Sprintf(`[{"source_character_id": %q, "concentration": true}]`, source.String()))
	campaignID := c.scene.CampaignID
	var events []Event
	characters, err := c.q.CharactersWithEffect(c.ctx, db.CharactersWithEffectParams{CampaignID: campaignID, Pattern: pattern})
	if err != nil {
		return nil, err
	}
	for _, id := range characters {
		t := target{characterID: &id}
		if t, err = c.reload(t); err != nil {
			return nil, err
		}
		if ev, err := c.withoutHeld(t, source, keep); err != nil {
			return nil, err
		} else if ev != nil {
			events = append(events, *ev)
		}
	}
	tokens, err := c.q.TokensWithEffect(c.ctx, db.TokensWithEffectParams{CampaignID: campaignID, Pattern: pattern})
	if err != nil {
		return nil, err
	}
	for _, id := range tokens {
		m, err := c.q.Token(c.ctx, db.TokenParams{ID: id, CampaignID: campaignID})
		if err != nil {
			return nil, err
		}
		ev, err := c.withoutHeld(target{marker: &m, state: markerPlay(m)}, source, keep)
		if err != nil {
			return nil, err
		}
		if ev != nil {
			events = append(events, *ev)
		}
	}
	return events, nil
}

func (c *command) withoutHeld(t target, source uuid.UUID, keep *uuid.UUID) (*Event, error) {
	var gone []Effect
	kept := slices.DeleteFunc(slices.Clone(t.state.Effects), func(e Effect) bool {
		if heldBy(e, source, keep) {
			gone = append(gone, e)
			return true
		}
		return false
	})
	if len(gone) == 0 {
		return nil, nil
	}
	if c.ended != nil {
		*c.ended = append(*c.ended, endedOf(t, gone)...)
	}
	after := t.state
	after.Effects = kept
	ev, err := c.save(t, after)
	return &ev, err
}

// setConcentration tells the character's viewers what it concentrates on now (nil: nothing), once its active spell
// has started or ended: the state's event carries it, and a save waiting for the old concentration is moot.
func (c *command) setConcentration(id uuid.UUID, spell *string) (Event, error) {
	t, err := c.reload(target{characterID: &id})
	if err != nil {
		return Event{}, err
	}
	after := t.state
	after.ConcentratingOn = spell
	after.ConcentrationSaveDC = nil
	if err := saveCharacterPlay(c.ctx, c.q, id, c.userID, after); err != nil {
		return Event{}, err
	}
	before := t.state
	return appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, draft{typ: CharacterUpdated,
		audience: AudienceAll, payload: characterUpdatedPayload{CharacterID: id, State: after, Previous: &before,
			Concentration: true}})
}
