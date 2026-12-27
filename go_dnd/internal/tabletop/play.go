package tabletop

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// The play commands: hit points, effects, concentration and undo, on a character (character_id: its
// state is the same in every scene) or a marker on the command's scene (token_id).
//
// Who: the DMs; whoever may edit the character, or a marker's controlling character (a summon); and for
// effect.add, a player casting on anything they can see on their scene, naming their character as the
// source. A player removes effects they added or that their character is the source of.

// Play command types.
const (
	HealthUpdate      = "health.update"
	HealthUndo        = "health.undo"
	EffectAdd         = "effect.add"
	EffectRemove      = "effect.remove"
	ConcentrationDrop = "concentration.drop"
)

var playCommandFields = map[string][]string{
	HealthUpdate: {"character_id", "token_id", "damage", "heal", "hp_current", "hp_temp", "hp_max", "armor_class",
		"exhaustion", "death_successes", "death_failures", "stable", "critical"},
	HealthUndo: {"character_id", "token_id"},
	EffectAdd: {"character_id", "token_id", "effect_kind", "condition", "name", "polarity", "key", "concentration",
		"source_character_id", "spell_id", "choice", "duration_amount", "duration_unit", "visibility", "ends_at",
		"ends_on_combatant_id"},
	EffectRemove:      {"character_id", "token_id", "effect_id"},
	ConcentrationDrop: {"character_id"},
}

// target is what a play command changes: a character, or a marker on the command's scene.
type target struct {
	characterID *uuid.UUID
	marker      *db.DndVttSceneToken
	state       PlayState
}

func (t target) id() uuid.UUID {
	if t.characterID != nil {
		return *t.characterID
	}
	return t.marker.ID
}

// target reads character_id or token_id (a marker; a character token's state is its character's).
func (c *command) target() (target, error) {
	var characterID *uuid.UUID
	if _, err := c.f.decode("character_id", &characterID, true); err != nil {
		return target{}, err
	}
	if (characterID != nil) == c.f.has("token_id") {
		return target{}, httpx.Unprocessable("name a character_id or a marker's token_id, not both")
	}
	if characterID != nil {
		if !c.viewer.Known[*characterID] {
			return target{}, httpx.Unprocessable("character_id: not a character in this campaign")
		}
		state, err := loadPlayState(c.ctx, c.q, *characterID)
		return target{characterID: characterID, state: state}, err
	}
	t, err := c.token()
	if err != nil {
		return target{}, err
	}
	if t.CharacterID != nil {
		return target{}, httpx.Unprocessable("token_id: a character's token; name its character_id")
	}
	return target{marker: &t, state: markerPlay(t)}, nil
}

// full: the caller may change the target's hit points and see all of it.
func (c *command) full(t target) bool {
	if t.characterID != nil {
		return c.viewer.fullHealth(*t.characterID)
	}
	return c.viewer.DM() || (t.marker.ControllerCharacterID != nil && c.viewer.Editable[*t.marker.ControllerCharacterID])
}

func (c *command) requireFull(t target) error {
	if c.full(t) {
		return nil
	}
	return httpx.Forbidden("only the campaign's DMs and whoever plays it can change that")
}

// onScene: the target has a token on the command's scene that the caller can see (a caster's target).
func (c *command) onScene(t target) (bool, error) {
	if t.marker != nil {
		return true, nil // c.token() checked its scene and layer
	}
	rows, err := c.q.SceneTokens(c.ctx, c.scene.ID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(rows, func(r db.SceneTokensRow) bool {
		return r.CharacterID != nil && *r.CharacterID == *t.characterID &&
			c.who.TokenVisible(accessToken(tokenRecordFromList(r)), c.viewer.Editable)
	}), nil
}

// save: a marker's change is logged on its own scene, so concentration ends on other scenes too.
func (c *command) save(t target, after PlayState) (Event, error) { return c.store(t, after, true) }

// store: a change that isn't undoable logs the state before as Before, which health.undo skips.
func (c *command) store(t target, after PlayState, undoable bool) (Event, error) {
	before := t.state
	previous, prior := &before, (*PlayState)(nil)
	if !undoable {
		previous, prior = nil, &before
	}
	if t.characterID != nil {
		if err := saveCharacterPlay(c.ctx, c.q, *t.characterID, c.userID, after); err != nil {
			return Event{}, err
		}
		return appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, draft{typ: CharacterUpdated,
			audience: AudienceAll, payload: characterUpdatedPayload{CharacterID: *t.characterID, State: after,
				Previous: previous, Before: prior}})
	}
	m := t.marker
	if err := c.q.SetTokenPlay(c.ctx, db.SetTokenPlayParams{ID: m.ID, CampaignID: m.CampaignID, HpCurrent: after.Current,
		HpMax: after.Max, HpTemp: after.Temp, ArmorClass: after.ArmorClass, Effects: effectsJSON(after.Effects),
		By: c.userID}); err != nil {
		return Event{}, err
	}
	rec, err := c.record(m.ID)
	if err != nil {
		return Event{}, err
	}
	if view, ok := c.viewer.Token(rec); ok && m.SceneID == c.scene.ID {
		c.answer = &view
	}
	sceneID := m.SceneID
	return appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, draft{typ: TokenUpdated,
		audience: tokenAudience(accessToken(rec)), sceneID: &sceneID, payload: tokenPayload{Token: rec, Previous: previous, Before: prior}})
}

// updateHealth is health.update: damage, healing, hit points set outright, temporary hit points,
// exhaustion and death saves; for a marker also its maximum and armor class (a character's come from its
// sheet each time, and are kept for the token's HP bar and AC shield).
func (c *command) updateHealth() (Event, error) {
	t, err := c.target()
	if err != nil {
		return Event{}, err
	}
	if err := c.requireFull(t); err != nil {
		return Event{}, err
	}
	ch, err := c.f.healthChange(t.marker != nil)
	if err != nil {
		return Event{}, err
	}
	state := t.state
	var maxHP int32
	edition := 0
	if t.characterID != nil {
		for _, key := range []string{"hp_max", "armor_class"} {
			if c.f.has(key) {
				return Event{}, httpx.Unprocessable("%s: a character's comes from its sheet", key)
			}
		}
		stats, err := c.sheetStats(*t.characterID)
		if err != nil {
			return Event{}, err
		}
		maxHP, edition = int32(max(stats.MaxHP, 1)), stats.Edition
		ac := int32(max(stats.ArmorClass, 0))
		state.ArmorClass = &ac
	} else {
		var setMax, setAC *int32
		if _, err := c.f.decode("hp_max", &setMax, true); err != nil {
			return Event{}, err
		}
		if _, err := c.f.decode("armor_class", &setAC, true); err != nil {
			return Event{}, err
		}
		if c.f.has("hp_max") {
			if setMax != nil && (*setMax < 1 || *setMax > 100_000) {
				return Event{}, httpx.Unprocessable("hp_max must be 1 to 100000")
			}
			state.Max = setMax
		}
		if c.f.has("armor_class") {
			if setAC != nil && (*setAC < 0 || *setAC > 100) {
				return Event{}, httpx.Unprocessable("armor_class must be 0 to 100")
			}
			state.ArmorClass = setAC
		}
		if state.Max == nil {
			if ch.damage != nil || ch.heal != nil || ch.setCurrent {
				return Event{}, httpx.Unprocessable("give the marker its hp_max first")
			}
			state.Temp = 0
			if ch.temp != nil {
				state.Temp = max(*ch.temp, 0)
			}
			return c.save(t, state)
		}
		maxHP = *state.Max
	}
	after, err := state.apply(ch, maxHP, edition)
	if err != nil {
		return Event{}, err
	}
	if err := c.noteDown(t, after); err != nil {
		return Event{}, err
	}
	if t.characterID != nil {
		if err := c.noteLife(*t.characterID, t.state, after); err != nil {
			return Event{}, err
		}
	}
	return c.save(t, after)
}

// healthChange reads health.update's damage (critical: a critical hit's), healing, hit points and temporary hit
// points; exhaustion, death saves and stable are a character's, not a marker's.
func (f fields) healthChange(marker bool) (change, error) {
	var ch change
	for _, n := range []struct {
		key string
		dst **int32
	}{{"damage", &ch.damage}, {"heal", &ch.heal}, {"hp_temp", &ch.temp}} {
		if _, err := f.decode(n.key, n.dst, false); err != nil {
			return ch, err
		}
	}
	present, err := f.decode("hp_current", &ch.current, true)
	if err != nil {
		return ch, err
	}
	ch.setCurrent = present
	if _, err := f.decode("critical", &ch.critical, false); err != nil {
		return ch, err
	}
	if _, err := f.decode("stable", &ch.stable, false); err != nil {
		return ch, err
	}
	if ch.stable != nil && marker {
		return ch, httpx.Unprocessable("stable: a character's, not a marker's")
	}
	for _, n := range []struct {
		key string
		dst **int16
	}{{"exhaustion", &ch.exhaustion}, {"death_successes", &ch.successes}, {"death_failures", &ch.failures}} {
		if _, err := f.decode(n.key, n.dst, false); err != nil {
			return ch, err
		}
		if *n.dst != nil && marker {
			return ch, httpx.Unprocessable("%s: a character's, not a marker's", n.key)
		}
	}
	return ch, nil
}

func (c *command) sheetStats(characterID uuid.UUID) (CharacterStats, error) {
	if c.stats == nil {
		return CharacterStats{}, errors.New("the table has no sheet numbers (Table.SetCharacterStats wasn't called)")
	}
	return c.stats(c.ctx, characterID)
}

// undoHealth is health.undo: the target's last change in the last 15 minutes is undone (its state
// before comes back: hit points, effects, death saves). Undoing again redoes it. A character keeps its
// sheet's current maximum and armor class.
func (c *command) undoHealth() (Event, error) {
	t, err := c.target()
	if err != nil {
		return Event{}, err
	}
	if err := c.requireFull(t); err != nil {
		return Event{}, err
	}
	row, err := c.q.LastPlayChange(c.ctx, db.LastPlayChangeParams{CampaignID: c.scene.CampaignID,
		Types: []string{CharacterUpdated, TokenUpdated}, Target: t.id().String()})
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, httpx.Conflict("nothing to undo from the last 15 minutes")
	}
	if err != nil {
		return Event{}, err
	}
	var p struct {
		Previous *PlayState `json:"previous"`
	}
	if json.Unmarshal(row.Payload, &p) != nil || p.Previous == nil {
		return Event{}, httpx.Conflict("nothing to undo from the last 15 minutes")
	}
	back := *p.Previous
	if back.Effects == nil {
		back.Effects = []Effect{}
	}
	if t.characterID != nil {
		back.Max, back.ArmorClass = t.state.Max, t.state.ArmorClass
		if back.Current != nil && back.Max != nil && *back.Current >= *back.Max {
			back.Current = nil
		}
	}
	return c.save(t, back)
}

// addEffect is effect.add. A concentration effect makes its source concentrate on it: a different spell
// it was concentrating on ends first, with everything that one held up.
func (c *command) addEffect() ([]Event, error) {
	t, err := c.target()
	if err != nil {
		return nil, err
	}
	e, err := c.f.readEffect(c.viewer.DM(), c.userID, c.viewer.Known)
	if err != nil {
		return nil, err
	}
	if e.SpellID != nil {
		if _, err := c.q.CatalogSpellName(c.ctx, *e.SpellID); errors.Is(err, pgx.ErrNoRows) {
			return nil, httpx.Unprocessable("spell_id: no such spell")
		} else if err != nil {
			return nil, err
		}
	}
	if err := c.effectDeadline(&e); err != nil {
		return nil, err
	}
	casting := e.SourceCharacterID != nil && c.viewer.Editable[*e.SourceCharacterID]
	full := c.full(t)
	if !full {
		seen, err := c.onScene(t)
		if err != nil {
			return nil, err
		}
		if !casting || !seen {
			return nil, httpx.Forbidden("add effects to what you play, or name your character as the caster")
		}
		if e.Visibility == VisibleOwner {
			return nil, httpx.Forbidden("visibility: owner is for effects on what you play")
		}
	}
	if e.SourceCharacterID != nil && !casting && !c.viewer.DM() && e.Concentration {
		return nil, httpx.Forbidden("only the DMs and its player can start a character's concentration")
	}
	// the same status again is allowed (shown as one, with each source). A concentration spell its caster
	// already keeps up here is a recast, though: endConcentration keeps that one, so it would be held twice.
	// One the viewer can't see isn't counted, so a hidden effect doesn't show through the refusal
	seen := func(x Effect) bool {
		return c.viewer.DM() || x.Visibility == VisibleAll || (x.Visibility == VisibleOwner && full)
	}
	if x := repeated(t.state.Effects, e, seen); x != nil && e.Concentration && x.Concentration {
		return nil, httpx.Conflict("it already has %s from that caster, kept up by their concentration", x.Name)
	}
	var events []Event
	if e.Concentration {
		ended, err := c.endConcentration(*e.SourceCharacterID, e.Name)
		if err != nil {
			return nil, err
		}
		events = append(events, ended...)
		// the target's state may have just changed (it held up the old concentration)
		if t, err = c.reload(t); err != nil {
			return nil, err
		}
	}
	list, err := withEffect(t.state.Effects, e)
	if err != nil {
		return nil, err
	}
	after := t.state
	after.Effects = list
	if e.Concentration && t.characterID != nil && *t.characterID == *e.SourceCharacterID {
		after.ConcentratingOn = &e.Name
		after.ConcentrationSaveDC = nil // a new concentration: the old one's save is moot
	}
	ev, err := c.save(t, after)
	if err != nil {
		return nil, err
	}
	events = append(events, ev)
	if e.Concentration && (t.characterID == nil || *t.characterID != *e.SourceCharacterID) {
		ev, err := c.setConcentration(*e.SourceCharacterID, &e.Name)
		if err != nil {
			return nil, err
		}
		if ev != nil {
			events = append(events, *ev)
		}
	}
	if e.Concentration {
		// a new concentration ends the caster's active spells its old one held up
		ended, err := c.endConcentrationSpells(*e.SourceCharacterID, &e.Name)
		if err != nil {
			return nil, err
		}
		events = append(events, ended...)
	}
	return events, nil
}

func (c *command) reload(t target) (target, error) {
	if t.characterID != nil {
		state, err := loadPlayState(c.ctx, c.q, *t.characterID)
		t.state = state
		return t, err
	}
	m, err := c.q.Token(c.ctx, db.TokenParams{ID: t.marker.ID, CampaignID: t.marker.CampaignID})
	if err != nil {
		return t, err
	}
	t.marker, t.state = &m, markerPlay(m)
	return t, nil
}

// removeEffect is effect.remove.
func (c *command) removeEffect() (Event, error) {
	t, err := c.target()
	if err != nil {
		return Event{}, err
	}
	var id uuid.UUID
	if present, err := c.f.decode("effect_id", &id, false); err != nil || !present {
		return Event{}, firstErr(err, httpx.Unprocessable("effect_id: field required"))
	}
	list, removed := withoutEffect(t.state.Effects, id)
	if removed == nil || (removed.Visibility == VisibleDMs && !c.viewer.DM()) {
		return Event{}, httpx.NotFound("Effect %s not found", id)
	}
	mine := removed.AddedBy == c.userID || (removed.SourceCharacterID != nil && c.viewer.Editable[*removed.SourceCharacterID])
	if !c.full(t) && !mine {
		return Event{}, httpx.Forbidden("remove effects on what you play, or that you added")
	}
	after := t.state
	after.Effects = list
	return c.save(t, after)
}

// dropConcentration is concentration.drop: the character stops concentrating, and everything its
// concentration held up ends, on every character and marker in the campaign.
func (c *command) dropConcentration() ([]Event, error) {
	var id uuid.UUID
	if present, err := c.f.decode("character_id", &id, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("character_id: field required"))
	}
	if !c.viewer.Known[id] {
		return nil, httpx.Unprocessable("character_id: not a character in this campaign")
	}
	if !c.viewer.fullHealth(id) {
		return nil, httpx.Forbidden("only the campaign's DMs and its player can end its concentration")
	}
	return c.endConcentrationOf(id)
}

// endConcentration removes every effect the source's concentration holds up (except on the spell keep,
// when given), from the campaign's characters and markers. Inside the table lock, so nothing is added
// meanwhile. The command's answer stays its target's.
func (c *command) endConcentration(source uuid.UUID, keep string) ([]Event, error) {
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

func (c *command) withoutHeld(t target, source uuid.UUID, keep string) (*Event, error) {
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

// setConcentration sets what the character concentrates on (nil: nothing); nil event when unchanged.
func (c *command) setConcentration(id uuid.UUID, spell *string) (*Event, error) {
	t, err := c.reload(target{characterID: &id})
	if err != nil {
		return nil, err
	}
	cur := t.state.ConcentratingOn
	if (cur == nil && spell == nil) || (cur != nil && spell != nil && *cur == *spell) {
		return nil, nil
	}
	after := t.state
	after.ConcentratingOn = spell
	after.ConcentrationSaveDC = nil // a new concentration: the old one's save is moot
	ev, err := c.save(t, after)
	return &ev, err
}
