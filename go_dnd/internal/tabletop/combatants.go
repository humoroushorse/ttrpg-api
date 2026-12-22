package tabletop

import (
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// startEncounter: by default every token on the tokens layer except characters whose player is on
// another scene. Markers nobody controls roll at once; players roll their own.
func (c *command) startEncounter() ([]Event, error) {
	if err := c.who.Require(access.RunFights); err != nil {
		return nil, err
	}
	if f, err := c.loadFight(); err != nil {
		return nil, err
	} else if f != nil {
		return nil, httpx.Conflict("a fight is already running on this scene")
	}
	rows, err := c.q.SceneTokens(c.ctx, c.scene.ID)
	if err != nil {
		return nil, err
	}
	f := &fight{tokens: make(map[uuid.UUID]TokenRecord, len(rows))}
	scene := make([]TokenRecord, len(rows))
	for i, r := range rows {
		scene[i] = tokenRecordFromList(r)
		f.tokens[r.ID] = scene[i]
	}
	var chosen []TokenRecord
	var ids []uuid.UUID
	if present, err := c.f.decode("token_ids", &ids, false); err != nil {
		return nil, err
	} else if present {
		seen := map[uuid.UUID]bool{}
		for _, id := range ids {
			tok, ok := f.tokens[id]
			if !ok {
				return nil, httpx.Unprocessable("token_ids: %s isn't a token on this scene", id)
			}
			if !seen[id] {
				seen[id] = true
				chosen = append(chosen, tok)
			}
		}
	} else {
		away, err := c.awayCharacters()
		if err != nil {
			return nil, err
		}
		for _, tok := range scene {
			if tok.Layer == access.LayerTokens && (tok.CharacterID == nil || !away[*tok.CharacterID]) {
				chosen = append(chosen, tok)
			}
		}
	}
	if len(chosen) > maxCombatants {
		return nil, httpx.Unprocessable("a fight holds at most %d combatants; name the token_ids", maxCombatants)
	}
	rollMarkers := true
	if _, err := c.f.decode("roll_markers", &rollMarkers, false); err != nil {
		return nil, err
	}
	enc, err := c.q.CreateEncounter(c.ctx, db.CreateEncounterParams{CampaignID: c.scene.CampaignID, SceneID: c.scene.ID, By: c.userID})
	if err != nil {
		return nil, err
	}
	f.encounter = enc
	bonuses, err := c.monsterBonuses(chosen...)
	if err != nil {
		return nil, err
	}
	// the order before the rows, so each is inserted with its final sort
	for _, tok := range chosen {
		cb := db.DndVttCombatant{ID: tok.ID, TokenID: tok.ID, EncounterID: enc.ID, InitiativeBonus: bonuses[tok.ID]}
		if rollMarkers && tok.Kind == "marker" && tok.ControllerCharacterID == nil {
			if err := c.roll(f, &cb, tok, RollNormal); err != nil {
				return nil, err
			}
		}
		f.combatants = append(f.combatants, cb)
		f.place(len(f.combatants) - 1)
	}
	records := make([]CombatantRecord, len(f.combatants))
	for i, cb := range f.combatants {
		row, err := c.q.AddCombatant(c.ctx, db.AddCombatantParams{EncounterID: enc.ID, TokenID: cb.TokenID,
			Initiative: cb.Initiative, InitiativeBonus: cb.InitiativeBonus, Roll: cb.Roll, Sort: int32(i), By: c.userID})
		if err != nil {
			return nil, err
		}
		f.combatants[i] = row
		records[i] = f.record(row)
	}
	if err := c.recordKnown(nil); err != nil {
		return nil, err
	}
	started, err := c.encounterEvent(EncounterStarted, encounterStartedPayload{Encounter: f.encounterRecord(), Combatants: records})
	if err != nil {
		return nil, err
	}
	if err := c.setTurn(f, Turn{}, &started.Seq); err != nil {
		return nil, err
	}
	counted, err := c.giveDeadlines(f, f.combatants)
	return append([]Event{started}, counted...), err
}

// awayCharacters: a DM's own characters are never away.
func (c *command) awayCharacters() (map[uuid.UUID]bool, error) {
	moved, err := c.q.MemberScenes(c.ctx, c.scene.CampaignID)
	if err != nil {
		return nil, err
	}
	where := make(map[uuid.UUID]uuid.UUID, len(moved))
	for _, m := range moved {
		where[m.UserID] = m.SceneID
	}
	rows, err := c.q.CampaignCharacterEditors(c.ctx, db.CampaignCharacterEditorsParams{CampaignID: c.scene.CampaignID, UserID: uuid.Nil})
	if err != nil {
		return nil, err
	}
	onActive := c.viewer.Active != nil && *c.viewer.Active == c.scene.ID
	roles := map[uuid.UUID]access.Role{}
	away := map[uuid.UUID]bool{}
	for _, r := range rows {
		if scene, ok := where[r.OwnerID]; ok {
			away[r.CharacterID] = scene != c.scene.ID
			continue
		}
		if onActive {
			continue
		}
		role, ok := roles[r.OwnerID]
		if !ok {
			row, err := c.q.CampaignAccess(c.ctx, db.CampaignAccessParams{UserID: r.OwnerID, CampaignID: c.scene.CampaignID})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
			if err == nil {
				role = access.CampaignFrom(c.scene.CampaignID, r.OwnerID, row.OwnerID, row.Role, row.Settings).Role
			}
			roles[r.OwnerID] = role
		}
		away[r.CharacterID] = role == access.Player
	}
	return away, nil
}

func (c *command) endEncounter() ([]Event, error) {
	if err := c.who.Require(access.RunFights); err != nil {
		return nil, err
	}
	f, err := c.requireFight()
	if err != nil {
		return nil, err
	}
	return c.endFight(f)
}

// endFight turns deadlines back into labels: 40 rounds left is "4 minutes".
func (c *command) endFight(f *fight) ([]Event, error) {
	pattern := fmt.Appendf(nil, `[{"deadline": {"encounter_id": %q}}]`, f.encounter.ID.String())
	targets, err := c.effectTargets(pattern)
	if err != nil {
		return nil, err
	}
	var events []Event
	turn := f.turn()
	for _, t := range targets {
		after := t.state
		after.Effects = slices.Clone(t.state.Effects)
		changed := false
		for i, e := range after.Effects {
			if e.Deadline == nil || e.Deadline.EncounterID != f.encounter.ID {
				continue
			}
			var anchor *Slot
			if id := e.Deadline.CombatantID; id != nil {
				if j := f.index(*id); j >= 0 {
					anchor = f.slot(j)
				}
			}
			label := asLabel(roundsLeft(*e.Deadline, anchor, turn))
			after.Effects[i].Duration, after.Effects[i].Deadline = &label, nil
			changed = true
		}
		if changed {
			ev, err := c.store(t, after, false)
			if err != nil {
				return nil, err
			}
			events = append(events, ev)
		}
	}
	stopped, err := c.stopSpellClocks(f)
	if err != nil {
		return nil, err
	}
	events = append(events, stopped...)
	tokenIDs := make([]uuid.UUID, len(f.combatants))
	for i, cb := range f.combatants {
		tokenIDs[i] = cb.TokenID
	}
	if err := c.logFightEnded(f); err != nil {
		return nil, err
	}
	if err := c.q.DeleteEncounter(c.ctx, db.DeleteEncounterParams{ID: f.encounter.ID, CampaignID: f.encounter.CampaignID}); err != nil {
		return nil, err
	}
	ended, err := c.encounterEvent(EncounterEnded, encounterEndedPayload{EncounterID: f.encounter.ID,
		Rounds: f.encounter.Round, TokenIDs: tokenIDs})
	return append(events, ended), err
}

func (c *command) addCombatant() ([]Event, error) {
	f, err := c.requireFight()
	if err != nil {
		return nil, err
	}
	t, err := c.token()
	if err != nil {
		return nil, err
	}
	tok, ok := f.tokens[t.ID]
	if !ok {
		return nil, httpx.NotFound("Token %s not found", t.ID)
	}
	dm := c.who.Can(access.RunFights)
	if !dm && !c.plays(tok) {
		return nil, httpx.Forbidden("add what you play to the fight: your characters and their summons")
	}
	if f.ofToken(t.ID) >= 0 {
		return nil, httpx.Conflict("it's in the fight already")
	}
	if len(f.combatants) >= maxCombatants {
		return nil, httpx.Conflict("the fight has %d combatants, the most it can have", maxCombatants)
	}
	cb := db.DndVttCombatant{TokenID: t.ID, EncounterID: f.encounter.ID}
	if present, err := c.f.decode("initiative_bonus", &cb.InitiativeBonus, false); err != nil {
		return nil, err
	} else if present {
		if err := c.bonusAllowed(dm, tok, cb.InitiativeBonus); err != nil {
			return nil, err
		}
	} else {
		bonuses, err := c.monsterBonuses(tok)
		if err != nil {
			return nil, err
		}
		cb.InitiativeBonus = bonuses[tok.ID]
	}
	roll := false
	if _, err := c.f.decode("roll", &roll, false); err != nil {
		return nil, err
	}
	mode, err := c.rollMode()
	if err != nil {
		return nil, err
	}
	if roll {
		if err := c.roll(f, &cb, tok, mode); err != nil {
			return nil, err
		}
	}
	before := f.slots()
	f.combatants = append(f.combatants, cb)
	f.place(len(f.combatants) - 1)
	if err := c.saveOrder(f, before); err != nil {
		return nil, err
	}
	i := f.ofToken(t.ID)
	row, err := c.q.AddCombatant(c.ctx, db.AddCombatantParams{EncounterID: f.encounter.ID, TokenID: t.ID,
		Initiative: cb.Initiative, InitiativeBonus: cb.InitiativeBonus, Roll: cb.Roll, Sort: f.combatants[i].Sort, By: c.userID})
	if err != nil {
		return nil, err
	}
	f.combatants[i] = row
	if tok.Layer == access.LayerTokens {
		if err := c.recordKnown(&row.ID); err != nil {
			return nil, err
		}
	}
	updated, err := c.encounterEvent(EncounterUpdated, encounterUpdatedPayload{EncounterID: f.encounter.ID,
		Combatants: []CombatantRecord{f.record(row)}, Order: f.ids()})
	if err != nil {
		return nil, err
	}
	counted, err := c.giveDeadlines(f, []db.DndVttCombatant{row})
	return append([]Event{updated}, counted...), err
}

// removeCombatant: the token stays. If it was its turn, the turn keeps its place.
func (c *command) removeCombatant() ([]Event, error) {
	f, err := c.requireFight()
	if err != nil {
		return nil, err
	}
	i, err := c.combatant(f, "combatant_id")
	if err != nil {
		return nil, err
	}
	cb := f.combatants[i]
	if !c.who.Can(access.RunFights) && !c.plays(f.tokens[cb.TokenID]) {
		return nil, httpx.Forbidden("take what you play out of the fight, or ask the DM")
	}
	if err := c.q.RemoveCombatant(c.ctx, db.RemoveCombatantParams{ID: cb.ID, EncounterID: cb.EncounterID}); err != nil {
		return nil, err
	}
	e, err := c.encounterEvent(EncounterUpdated, encounterUpdatedPayload{EncounterID: f.encounter.ID, Removed: []uuid.UUID{cb.ID}})
	return []Event{e}, err
}

// rollInitiative: players roll what they play, once; DMs anyone, again too.
func (c *command) rollInitiative() ([]Event, error) {
	f, err := c.requireFight()
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	if present, err := c.f.decode("combatant_ids", &ids, false); err != nil || !present || len(ids) == 0 {
		return nil, firstErr(err, httpx.Unprocessable("combatant_ids: at least one is required"))
	}
	if len(ids) > maxCombatants {
		return nil, httpx.Unprocessable("combatant_ids: at most %d", maxCombatants)
	}
	mode, err := c.rollMode()
	if err != nil {
		return nil, err
	}
	rolled, err := c.rolledInitiative(mode, len(ids))
	if err != nil {
		return nil, err
	}
	dm := c.who.Can(access.RunFights)
	before := f.slots()
	var changed []uuid.UUID
	for _, id := range ids {
		i := f.index(id)
		if i < 0 {
			return nil, httpx.NotFound("Combatant %s not found", id)
		}
		if slices.Contains(changed, id) {
			continue
		}
		tok := f.tokens[f.combatants[i].TokenID]
		if !c.who.TokenVisible(accessToken(tok), c.viewer.Editable) {
			return nil, httpx.NotFound("Combatant %s not found", id)
		}
		if !dm {
			if !c.plays(tok) {
				return nil, httpx.Forbidden("roll for what you play")
			}
			if f.combatants[i].Initiative != nil {
				return nil, httpx.Conflict("it has rolled already; only the campaign's DMs change an initiative")
			}
		}
		if err := c.rollWith(f, &f.combatants[i], tok, mode, rolled); err != nil {
			return nil, err
		}
		if err := c.writeCombatant(f, i); err != nil {
			return nil, err
		}
		f.place(i)
		changed = append(changed, id)
	}
	if err := c.saveOrder(f, before); err != nil {
		return nil, err
	}
	e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, changed, true))
	return []Event{e}, err
}

// sortInitiative: ties and those not rolled keep their places relative to each other.
func (c *command) sortInitiative() ([]Event, error) {
	if err := c.who.Require(access.RunFights); err != nil {
		return nil, err
	}
	f, err := c.requireFight()
	if err != nil {
		return nil, err
	}
	before := f.slots()
	slices.SortStableFunc(f.combatants, func(a, b db.DndVttCombatant) int { return compareRanks(rankOf(a), rankOf(b)) })
	if err := c.saveOrder(f, before); err != nil {
		return nil, err
	}
	e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, nil, true))
	return []Event{e}, err
}

// updateCombatant: players may only set what they used this turn (reaction, action, bonus action, movement used). A DM's bonus moves the total with the rolled d20.
func (c *command) updateCombatant() ([]Event, error) {
	f, err := c.requireFight()
	if err != nil {
		return nil, err
	}
	i, err := c.combatant(f, "combatant_id")
	if err != nil {
		return nil, err
	}
	id := f.combatants[i].ID
	tok := f.tokens[f.combatants[i].TokenID]
	dm := c.who.Can(access.RunFights)
	if !dm {
		for _, key := range []string{"initiative", "initiative_bonus", "before_combatant_id", "moved_away", "movement_extra"} {
			if c.f.has(key) {
				return nil, httpx.Forbidden("only the campaign's DMs change %s", key)
			}
		}
		if !c.plays(tok) {
			return nil, httpx.Forbidden("mark the reaction of what you play")
		}
	}
	cb := &f.combatants[i]
	if _, err := c.f.decode("reaction_used", &cb.ReactionUsed, false); err != nil {
		return nil, err
	}
	if err := c.updateTurnUse(cb); err != nil {
		return nil, err
	}
	wasAway := cb.MovedAway
	if _, err := c.f.decode("moved_away", &cb.MovedAway, false); err != nil {
		return nil, err
	}
	rerank := false
	if wasAway && !cb.MovedAway {
		backFromAway(cb)
		rerank = true
	}
	if c.f.has("initiative") {
		var total *int32
		if _, err := c.f.decode("initiative", &total, true); err != nil {
			return nil, err
		}
		if total != nil && (*total < -100 || *total > 100) {
			return nil, httpx.Unprocessable("initiative must be -100 to 100")
		}
		cb.Initiative, cb.Roll, rerank = total, nil, true
	}
	if c.f.has("initiative_bonus") {
		if _, err := c.f.decode("initiative_bonus", &cb.InitiativeBonus, false); err != nil {
			return nil, err
		}
		if err := c.bonusAllowed(dm, tok, cb.InitiativeBonus); err != nil {
			return nil, err
		}
		if cb.Roll != nil {
			total := min(max(*cb.Roll+cb.InitiativeBonus, -100), 100)
			cb.Initiative, rerank = &total, true
		}
	}
	if err := c.writeCombatant(f, i); err != nil {
		return nil, err
	}
	before := f.slots()
	reordered := false
	if c.f.has("before_combatant_id") {
		var next *uuid.UUID
		if _, err := c.f.decode("before_combatant_id", &next, true); err != nil {
			return nil, err
		}
		moving := f.combatants[i]
		rest := slices.Delete(slices.Clone(f.combatants), i, i+1)
		at := len(rest)
		if next != nil {
			if at = slices.IndexFunc(rest, func(x db.DndVttCombatant) bool { return x.ID == *next }); at < 0 {
				return nil, httpx.Unprocessable("before_combatant_id: not another combatant in this fight")
			}
		}
		f.combatants, reordered = slices.Insert(rest, at, moving), true
	} else if rerank {
		f.place(i)
		reordered = true
	}
	if reordered {
		if err := c.saveOrder(f, before); err != nil {
			return nil, err
		}
	}
	e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, []uuid.UUID{id}, reordered))
	return []Event{e}, err
}

// rolledInitiative is initiative.roll's rolled: the d20s rolled at the table, for one combatant, when the campaign's
// players roll their own dice (play.dice); nil when left out, for the server to roll.
func (c *command) rolledInitiative(mode string, combatants int) ([]int32, error) {
	var rolled []int32
	if present, err := c.f.decode("rolled", &rolled, false); err != nil || !present {
		return nil, err
	}
	if c.who.Play.Dice != access.DicePlayers {
		return nil, httpx.Unprocessable("rolled: this campaign's dice are rolled by the app (its play settings)")
	}
	if combatants != 1 {
		return nil, httpx.Unprocessable("rolled: for one combatant at a time")
	}
	want := 1
	if mode == RollAdvantage || mode == RollDisadvantage {
		want = 2
	}
	if len(rolled) != want {
		return nil, httpx.Unprocessable("rolled: %d d20s for mode %s", want, mode)
	}
	for _, n := range rolled {
		if n < 1 || n > 20 {
			return nil, httpx.Unprocessable("rolled: each d20 is 1 to 20")
		}
	}
	return rolled, nil
}
