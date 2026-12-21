package tabletop

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// A cast's area on the map (active_spells.go): area.add's spell area, named for the cast's caster and spell, and
// linked to its active spell, or for an instantaneous spell left unlinked to go when the fight's turn moves on.

// castArea reads a cast's area: area.add's fields for a spell area, which the cast names the caster and spell of.
// Nil when there's none.
func (c *command) castArea() (fields, error) {
	var area map[string]json.RawMessage
	if present, err := c.f.decode("area", &area, false); err != nil || !present {
		return nil, err
	}
	for key := range area {
		if !slices.Contains(castAreaFields, key) {
			return nil, httpx.Unprocessable("area.%s: extra field not permitted", key)
		}
	}
	return fields(area), nil
}

// placeArea puts a cast's area on this scene, as area.add would (who may draw a spell area there, its cells), linked to
// the active spell (none for an instantaneous one, its ID nil): the area.added event and the area's id.
func (c *command) placeArea(row db.DndVttActiveSpellView, area fields, endsWithTurn bool) (Event, uuid.UUID, error) {
	f := fields{}
	for key, raw := range area {
		f[key] = raw
	}
	given := map[string]any{"area_kind": "spell", "spell_name": row.SpellName}
	if row.SpellID != nil {
		given["spell_id"] = *row.SpellID
	}
	// cast from a token, the token gives the caster (checked below); else the cast's character
	if _, fromToken := f["caster_token_id"]; !fromToken {
		given["caster_character_id"] = row.CharacterID
	}
	for key, value := range given {
		raw, err := json.Marshal(value)
		if err != nil {
			return Event{}, uuid.Nil, err
		}
		f[key] = raw
	}
	if _, named := f["name"]; !named {
		f["name"], _ = json.Marshal(row.SpellName)
	}
	sub := *c
	sub.f, sub.areaEndsWithTurn = f, endsWithTurn
	// an instantaneous spell's has no active spell
	if row.ID != uuid.Nil {
		sub.areaOfSpell = &row.ID
	}
	e, err := sub.addArea()
	if err != nil {
		return Event{}, uuid.Nil, inArea(err)
	}
	var added areaPayload
	if err := json.Unmarshal(e.Payload, &added); err != nil {
		return Event{}, uuid.Nil, err
	}
	if caster := added.Area.CasterCharacterID; caster == nil || *caster != row.CharacterID {
		return Event{}, uuid.Nil, httpx.Unprocessable("area.caster_token_id: the caster's own token, or a summon it controls")
	}
	return e, added.Area.ID, nil
}

// inArea names the area an error is about, keeping its status.
func inArea(err error) error {
	var answer *httpx.Error
	if !errors.As(err, &answer) {
		return err
	}
	named := *answer
	named.Detail = "area." + answer.Detail
	return &named
}

type instantPayload struct {
	CharacterID uuid.UUID `json:"character_id"`
	SpellName   string    `json:"spell_name"`
	Level       int       `json:"level"`
	Slot        string    `json:"slot"`
}

// instantaneous: the catalog's duration says the spell is over once cast (Fireball, Cure Wounds).
func instantaneous(kind *string) bool { return kind != nil && *kind == "instantaneous" }

// instantSpell: the catalog spell, if it's still there, is instantaneous.
func (c *command) instantSpell(spellID *uuid.UUID) (bool, error) {
	if spellID == nil {
		return false, nil
	}
	spell, err := c.q.CatalogSpellForCast(c.ctx, *spellID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && instantaneous(spell.DurationKind), err
}

// castUses marks the action, bonus action or reaction a cast took (uses), and the spell as just used.
func (c *command) castUses(t target, spellID uuid.UUID) ([]Event, error) {
	var uses string
	if _, err := c.f.decode("uses", &uses, false); err != nil {
		return nil, err
	}
	if uses != "" {
		if err := oneOf("uses", uses, UsesAction, UsesBonusAction, UsesReaction); err != nil {
			return nil, err
		}
	}
	events, err := c.markUse(t, uses)
	if err != nil {
		return nil, err
	}
	return events, c.usedAction(*t.characterID, "spell:"+spellID.String())
}

// inFight: a fight on this scene has begun, so a turn moving on takes an instantaneous spell's shape away.
func (c *command) inFight() (bool, error) {
	f, err := c.loadFight()
	return err == nil && f != nil && f.encounter.Round > 0, err
}

// castInstant is the rest of spell.cast for an instantaneous spell: no active spell, its shape (when it has one)
// until the turn moves on in a fight, else until removed.
func (c *command) castInstant(name string, casterID uuid.UUID, spellID *uuid.UUID, level int, slot string, area fields,
	events []Event) ([]Event, error) {
	if area != nil {
		fighting, err := c.inFight()
		if err != nil {
			return nil, err
		}
		row := db.DndVttActiveSpellView{CampaignID: c.scene.CampaignID, CharacterID: casterID, SpellID: spellID, SpellName: name}
		e, _, err := c.placeArea(row, area, fighting)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	e, err := c.campaignEvent(SpellCastInstant, instantPayload{CharacterID: casterID, SpellName: name, Level: level,
		Slot: slot})
	return append(events, e), err
}

// placeInstant is spell.place of an instantaneous spell cast from the sheet: its shape goes down unlinked, and the
// active spell that waited for it ends.
func (c *command) placeInstant(row db.DndVttActiveSpellView, area fields) ([]Event, error) {
	fighting, err := c.inFight()
	if err != nil {
		return nil, err
	}
	unlinked := row
	unlinked.ID = uuid.Nil
	added, _, err := c.placeArea(unlinked, area, fighting)
	if err != nil {
		return nil, err
	}
	ended, err := c.endSpells([]db.DndVttActiveSpellView{row}, EndedByPlacing)
	return append([]Event{added}, ended...), err
}
