package tabletop

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

// The saves the game asks for (docs/audit-2026-12.md, part 2d): a death save while dying, and a concentration save
// after damage while concentrating (PlayState.ConcentrationSaveDC). save.roll rolls one from the character's sheet
// (or takes what was rolled with real dice), writes its card and applies it. health.revive brings a dead character
// back with 1 hit point.

// Save and revive command types.
const (
	SaveRoll     = "save.roll"
	HealthRevive = "health.revive"
)

// The saves save.roll rolls.
const (
	SaveDeath         = "death"
	SaveConcentration = "concentration"
)

var saveCommandFields = map[string][]string{
	SaveRoll:     {"character_id", "save", "mode", "use", "skip", "entered"},
	HealthRevive: {"character_id"},
}

// saveAsk is save.roll's fields past its character.
type saveAsk struct {
	save      string
	mode      string
	use, skip []string
	entered   *playlog.Entered
}

func (f fields) saveAsk() (saveAsk, error) {
	ask := saveAsk{mode: dice.Normal}
	if present, err := f.decode("save", &ask.save, false); err != nil || !present {
		return ask, firstErr(err, httpx.Unprocessable("save: field required (death or concentration)"))
	}
	if err := oneOf("save", ask.save, SaveDeath, SaveConcentration); err != nil {
		return ask, err
	}
	if _, err := f.decode("mode", &ask.mode, false); err != nil {
		return ask, err
	}
	if err := oneOf("mode", ask.mode, dice.Normal, dice.Advantage, dice.Disadvantage); err != nil {
		return ask, err
	}
	for field, value := range map[string]*[]string{"use": &ask.use, "skip": &ask.skip} {
		if _, err := f.decode(field, value, false); err != nil {
			return ask, err
		}
	}
	_, err := f.decode("entered", &ask.entered, true)
	return ask, err
}

// checkSave: the character's state calls for the save.
func checkSave(state PlayState, save string) error {
	if save == SaveDeath && !state.dying() {
		return httpx.Conflict("only a dying character (at 0 hit points, not stable or dead) makes death saves")
	}
	if save == SaveConcentration && (state.ConcentrationSaveDC == nil || state.ConcentratingOn == nil) {
		return httpx.Conflict("no concentration save is waiting")
	}
	return nil
}

// saveRolled is how a save came out.
type saveRolled struct {
	payload playlog.RollPayload
	passed  bool
	// the d20 that counted came up 20 or 1; 0 for neither, or for an outcome told without a total
	natural int
}

// rollSave builds the save from the character's sheet and what's on it (a death save: what adds to every save; a
// concentration save: a Constitution save against the waiting DC), and rolls it or takes the entered result.
func rollSave(ctx context.Context, build playlog.BuildFunc, campaignID, characterID uuid.UUID, dm bool, ask saveAsk,
	state PlayState) (saveRolled, error) {
	if build == nil {
		return saveRolled{}, fmt.Errorf("tabletop: no sheet roll builder (Table.SetSheetRolls wasn't called)")
	}
	request := sheetroll.Request{Kind: sheetroll.KindDeath, Use: ask.use, Skip: ask.skip, Mode: ask.mode, DM: dm}
	if ask.save == SaveConcentration {
		request.Kind, request.Ability = sheetroll.KindSave, "con"
	}
	built, err := build(ctx, campaignID, characterID, request)
	if err != nil {
		return saveRolled{}, err
	}
	payload, err := playlog.SheetPayload(request, built, characterID, nil, ask.entered, rollDie)
	if err != nil {
		return saveRolled{}, err
	}
	out := saveRolled{payload: payload, natural: payload.Natural}
	if payload.Origin != playlog.OriginEntered {
		out.natural = naturalOf(payload.Terms)
	}
	target := 10
	if ask.save == SaveConcentration {
		target = int(*state.ConcentrationSaveDC)
		out.payload.Kind, out.payload.DC = SaveConcentration, target
		out.payload.Purpose = fmt.Sprintf("Concentration save (DC %d)", target)
	}
	switch payload.Outcome {
	case playlog.OutcomePassed, playlog.OutcomeFailed:
		out.passed = payload.Outcome == playlog.OutcomePassed
	default:
		out.passed = payload.Total >= target
	}
	if out.passed {
		out.payload.Outcome = playlog.OutcomePassed
	} else {
		out.payload.Outcome = playlog.OutcomeFailed
	}
	return out, nil
}

// naturalOf is what the d20 that counted came up, when it's a 20 or a 1.
func naturalOf(terms dice.Expression) int {
	for _, t := range terms {
		if t.Sides != 20 || len(t.Rolls) == 0 {
			continue
		}
		kept := 0
		if t.Kept != nil {
			kept = *t.Kept
		}
		if n := t.Rolls[kept]; n == 20 || n == 1 {
			return n
		}
		return 0
	}
	return 0
}

// afterDeathSave is the state after a death save, and what it did: a natural 20 is back up with 1 hit point, a
// natural 1 two failures; three successes is stable, three failures dead.
func (p PlayState) afterDeathSave(r saveRolled, maxHP int32) (PlayState, string) {
	switch {
	case r.natural == 20:
		return p.revived(maxHP), "Back up with 1 HP"
	case !r.passed:
		failures := int16(1)
		if r.natural == 1 {
			failures = 2
		}
		p.DeathFailures = min(p.DeathFailures+failures, 3)
		if p.DeathFailures >= 3 {
			return p, "Dead"
		}
		if failures == 2 {
			return p, "Two failures"
		}
		return p, "Failure"
	}
	p.DeathSuccesses++
	if p.DeathSuccesses >= 3 {
		p.DeathSuccesses, p.DeathFailures, p.Stable = 0, 0, true
		return p, "Stable"
	}
	return p, "Success"
}

// lifeNote is what a change of state says in the log: it died, it's stable, it came back; "" for none.
func lifeNote(before, after PlayState) (string, string) {
	switch {
	case !before.dead() && after.dead():
		return "died", "died"
	case before.dead() && !after.dead():
		return "came back with 1 HP", "revived"
	case !before.Stable && after.Stable:
		return "is stable", "stable"
	}
	return "", ""
}

// rollSave is save.roll at the table: the DMs and whoever plays the character.
func (c *command) rollSave() ([]Event, error) {
	ask, err := c.f.saveAsk()
	if err != nil {
		return nil, err
	}
	t, err := c.target()
	if err != nil {
		return nil, err
	}
	if t.characterID == nil {
		return nil, httpx.Unprocessable("token_id: a marker's saves are the DM's to roll")
	}
	if err := c.requireFull(t); err != nil {
		return nil, err
	}
	if err := checkSave(t.state, ask.save); err != nil {
		return nil, err
	}
	if err := playlog.AllowEntered(ask.entered, c.who.Play.Dice, true); err != nil {
		return nil, err
	}
	id := *t.characterID
	rolled, err := rollSave(c.ctx, c.rolls, c.scene.CampaignID, id, c.viewer.DM(), ask, t.state)
	if err != nil {
		return nil, err
	}
	var after PlayState
	if ask.save == SaveDeath {
		stats, err := c.sheetStats(id)
		if err != nil {
			return nil, err
		}
		after, rolled.payload.Result = t.state.afterDeathSave(rolled, int32(max(stats.MaxHP, 1)))
	} else {
		after, rolled.payload.Result = t.state, "Kept"
		after.ConcentrationSaveDC = nil
		if !rolled.passed {
			rolled.payload.Result = "Lost " + *t.state.ConcentratingOn
		}
	}
	if err := c.logSave(id, rolled.payload); err != nil {
		return nil, err
	}
	if ask.save == SaveConcentration && !rolled.passed {
		return c.endConcentrationOf(id)
	}
	ev, err := c.save(t, after)
	if err != nil {
		return nil, err
	}
	return []Event{ev}, c.noteLife(id, t.state, after)
}

// logSave writes a save's card, as its roller shares their rolls, in the fight on the command's scene.
func (c *command) logSave(characterID uuid.UUID, payload playlog.RollPayload) error {
	if c.q == nil {
		return nil
	}
	name, _, err := playlog.Character(c.ctx, c.q.Conn(), characterID)
	if err != nil {
		return err
	}
	audience, err := c.rollAudience(false, c.userID)
	if err != nil {
		return err
	}
	fightID, err := c.fightNow()
	if err != nil {
		return err
	}
	return c.writeLog(playlog.Draft{Kind: playlog.KindRolls, EncounterID: fightID, Audience: audience,
		CharacterID: &characterID, Speaker: name, Body: payload.Body() + ". " + payload.Result, Payload: payload})
}

// noteLife logs that a character died, became stable or came back: to its owner and the DMs, as only they see its
// death saves (other players see it down).
func (c *command) noteLife(characterID uuid.UUID, before, after PlayState) error {
	body, what := lifeNote(before, after)
	if body == "" || c.q == nil {
		return nil
	}
	name, owner, err := playlog.Character(c.ctx, c.q.Conn(), characterID)
	if err != nil {
		return err
	}
	return c.writeLog(playlog.Draft{Kind: playlog.KindCombat, Audience: campaignfeed.AudienceSelfDMs, UserID: owner,
		CharacterID: &characterID, Speaker: name, Body: name + " " + body, Payload: map[string]any{"life": what}})
}

// revive is health.revive: a dead character back with 1 hit point and its saves cleared; its effects stay (Gentle
// Repose). The DMs, and its players when the table's revive setting is players.
func (c *command) revive() ([]Event, error) {
	t, err := c.target()
	if err != nil {
		return nil, err
	}
	if t.characterID == nil {
		return nil, httpx.Unprocessable("token_id: a marker comes back with health.update")
	}
	if !c.viewer.DM() && (c.table.Revive != RevivePlayers || !c.viewer.Editable[*t.characterID]) {
		return nil, httpx.Forbidden("only the campaign's DMs bring characters back (the table's Revive setting)")
	}
	if !t.state.dead() {
		return nil, httpx.Conflict("it isn't dead")
	}
	stats, err := c.sheetStats(*t.characterID)
	if err != nil {
		return nil, err
	}
	after := t.state.revived(int32(max(stats.MaxHP, 1)))
	ev, err := c.save(t, after)
	if err != nil {
		return nil, err
	}
	return []Event{ev}, c.noteLife(*t.characterID, t.state, after)
}

// endConcentrationOf ends the character's concentration and everything it held up (concentration.drop's work).
func (c *command) endConcentrationOf(id uuid.UUID) ([]Event, error) {
	events, err := c.endConcentrationSpells(id)
	if err != nil {
		return nil, err
	}
	held, err := c.endConcentration(id, nil)
	if err != nil {
		return nil, err
	}
	events = append(events, held...)
	// one the table doesn't see (cast with no campaign) ends too
	if err := c.q.RemoveStrayConcentration(c.ctx, db.RemoveStrayConcentrationParams{CharacterID: id,
		CampaignID: c.scene.CampaignID}); err != nil {
		return nil, err
	}
	ev, err := c.setConcentration(id, nil)
	return append(events, ev), err
}

// rollSave is save.roll with no campaign: the roll's card in the character's own log.
func (s solo) rollSave(before PlayState) (PlayState, playlog.Entry, error) {
	ask, err := s.f.saveAsk()
	if err != nil {
		return before, playlog.Entry{}, err
	}
	if err := checkSave(before, ask.save); err != nil {
		return before, playlog.Entry{}, err
	}
	if err := playlog.AllowEntered(ask.entered, s.dice, false); err != nil {
		return before, playlog.Entry{}, err
	}
	rolled, err := rollSave(s.ctx, s.rolls, uuid.Nil, s.characterID, false, ask, before)
	if err != nil {
		return before, playlog.Entry{}, err
	}
	var after PlayState
	if ask.save == SaveDeath {
		stats, err := s.sheetStats()
		if err != nil || stats == nil {
			return before, playlog.Entry{}, firstErr(err, fmt.Errorf("tabletop: no sheet numbers"))
		}
		after, rolled.payload.Result = before.afterDeathSave(rolled, int32(max(stats.MaxHP, 1)))
	} else {
		after, rolled.payload.Result = before, "Kept"
		after.ConcentrationSaveDC = nil
		if !rolled.passed {
			rolled.payload.Result = "Lost " + *before.ConcentratingOn
			if after, err = s.endConcentration(before, nil); err != nil {
				return before, playlog.Entry{}, err
			}
			after.ConcentrationSaveDC = nil
		}
	}
	var commandID *uuid.UUID
	if _, err := s.f.decode("command_id", &commandID, true); err != nil {
		return before, playlog.Entry{}, err
	}
	entry, err := playlog.WriteOwnRoll(s.ctx, s.q.Conn(), s.characterID, s.userID,
		rolled.payload.Body()+". "+rolled.payload.Result, rolled.payload, commandID)
	if err != nil {
		return before, playlog.Entry{}, err
	}
	return after, entry, s.noteLife(before, after)
}

// revive is health.revive with no campaign: its owner and editors.
func (s solo) revive(before PlayState) (PlayState, error) {
	if !before.dead() {
		return before, httpx.Conflict("it isn't dead")
	}
	stats, err := s.sheetStats()
	if err != nil || stats == nil {
		return before, firstErr(err, fmt.Errorf("tabletop: no sheet numbers"))
	}
	return before.revived(int32(max(stats.MaxHP, 1))), nil
}

// noteLife is the table's noteLife in the character's own log.
func (s solo) noteLife(before, after PlayState) error {
	body, what := lifeNote(before, after)
	if body == "" {
		return nil
	}
	name, _, err := playlog.Character(s.ctx, s.q.Conn(), s.characterID)
	if err != nil {
		return err
	}
	return playlog.WriteOwnNote(s.ctx, s.q.Conn(), s.characterID, s.userID, playlog.KindCombat, name+" "+body,
		map[string]any{"life": what})
}
