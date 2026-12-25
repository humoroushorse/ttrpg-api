package tabletop

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// fight leaves out combatants whose token isn't shown (a soft-deleted character's).
type fight struct {
	encounter  db.DndVttEncounter
	combatants []db.DndVttCombatant
	tokens     map[uuid.UUID]TokenRecord
	// by token: both d20s of a roll with advantage or disadvantage in this command, for its event
	dice map[uuid.UUID][2]int32
}

// loadFight is nil when no fight is running.
func (c *command) loadFight() (*fight, error) {
	enc, err := c.q.SceneEncounter(c.ctx, db.SceneEncounterParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := c.q.Combatants(c.ctx, db.CombatantsParams{UserID: uuid.Nil, EncounterID: enc.ID})
	if err != nil {
		return nil, err
	}
	tokens, err := c.q.SceneTokens(c.ctx, c.scene.ID)
	if err != nil {
		return nil, err
	}
	f := &fight{encounter: enc, tokens: make(map[uuid.UUID]TokenRecord, len(tokens))}
	for _, t := range tokens {
		f.tokens[t.ID] = tokenRecordFromList(t)
	}
	if err := combatantTokensElsewhere(c.ctx, c.q, enc, f.tokens); err != nil {
		return nil, err
	}
	for _, r := range rows {
		if _, ok := f.tokens[r.TokenID]; ok {
			f.combatants = append(f.combatants, combatantFromRow(r))
		}
	}
	return f, nil
}

func combatantFromRow(r db.CombatantsRow) db.DndVttCombatant {
	return db.DndVttCombatant{ID: r.ID, EncounterID: r.EncounterID, TokenID: r.TokenID, Initiative: r.Initiative,
		InitiativeBonus: r.InitiativeBonus, Roll: r.Roll, Sort: r.Sort, ReactionUsed: r.ReactionUsed,
		HiddenSnapshot: r.HiddenSnapshot, MovedAway: r.MovedAway, ActionUsed: r.ActionUsed,
		BonusActionUsed: r.BonusActionUsed, MovementUsed: r.MovementUsed, MovementExtra: r.MovementExtra, Speed: r.Speed,
		CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, UpdatedAt: r.UpdatedAt, UpdatedBy: r.UpdatedBy}
}

func (c *command) requireFight() (*fight, error) {
	f, err := c.loadFight()
	if err == nil && f == nil {
		err = httpx.Conflict("no fight is running on this scene")
	}
	return f, err
}

func (f *fight) turn() Turn {
	t := Turn{Round: f.encounter.Round, CombatantID: f.encounter.TurnCombatantID}
	if f.encounter.TurnSort != nil {
		t.Sort = *f.encounter.TurnSort
	}
	return t
}

func (f *fight) slots() []Slot {
	out := make([]Slot, len(f.combatants))
	for i, cb := range f.combatants {
		out[i] = Slot{ID: cb.ID, Sort: cb.Sort}
	}
	return out
}

// turnSlots: the order turns go round, without those moved to Away.
func (f *fight) turnSlots() []Slot {
	out := make([]Slot, 0, len(f.combatants))
	for _, cb := range f.combatants {
		if !cb.MovedAway {
			out = append(out, Slot{ID: cb.ID, Sort: cb.Sort})
		}
	}
	return out
}

func (f *fight) ids() []uuid.UUID {
	out := make([]uuid.UUID, len(f.combatants))
	for i, cb := range f.combatants {
		out[i] = cb.ID
	}
	return out
}

func (f *fight) index(id uuid.UUID) int {
	return slices.IndexFunc(f.combatants, func(cb db.DndVttCombatant) bool { return cb.ID == id })
}

func (f *fight) ofToken(tokenID uuid.UUID) int {
	return slices.IndexFunc(f.combatants, func(cb db.DndVttCombatant) bool { return cb.TokenID == tokenID })
}

func (f *fight) inFight(id uuid.UUID) bool { return f.index(id) >= 0 }

func (f *fight) slot(i int) *Slot {
	return &Slot{ID: f.combatants[i].ID, Sort: f.combatants[i].Sort}
}

// anchorFor: the caster's turn when it's in the fight, else the current one, else none (a round's start).
func (f *fight) anchorFor(source *uuid.UUID) *Slot {
	if source != nil {
		for i, cb := range f.combatants {
			if tok := f.tokens[cb.TokenID]; tok.CharacterID != nil && *tok.CharacterID == *source {
				return f.slot(i)
			}
		}
	}
	if id := f.encounter.TurnCombatantID; id != nil {
		if i := f.index(*id); i >= 0 {
			return f.slot(i)
		}
	}
	return nil
}

func (f *fight) record(cb db.DndVttCombatant) CombatantRecord {
	tok := f.tokens[cb.TokenID]
	out := combatantRecord(cb, tok)
	if dice, ok := f.dice[cb.TokenID]; ok {
		out.Dice = dice[:]
	}
	return out
}

func (f *fight) encounterRecord() EncounterRecord {
	e := f.encounter
	return EncounterRecord{ID: e.ID, SceneID: e.SceneID, Round: e.Round, TurnCombatantID: e.TurnCombatantID, TurnSeq: e.TurnSeq}
}

func rankOf(cb db.DndVttCombatant) *Rank {
	if cb.Initiative == nil {
		return nil
	}
	return &Rank{Initiative: *cb.Initiative, Bonus: cb.InitiativeBonus}
}

// place moves combatants[i] by its initiative; the others keep their places, a DM's drags too.
func (f *fight) place(i int) {
	moving := f.combatants[i]
	rest := slices.Delete(slices.Clone(f.combatants), i, i+1)
	ranked := make([]Ranked, len(rest))
	for j, cb := range rest {
		ranked[j] = Ranked{ID: cb.ID, Rank: rankOf(cb)}
	}
	f.combatants = slices.Insert(rest, placeByRank(ranked, rankOf(moving), tiebreak), moving)
}

// saveOrder: a combatant not inserted yet gets its sort in memory only.
func (c *command) saveOrder(f *fight, before []Slot) error {
	slots, turn := reorder(before, f.ids(), f.turn())
	ids, sorts := make([]uuid.UUID, len(slots)), make([]int32, len(slots))
	for i, s := range slots {
		ids[i], sorts[i] = s.ID, s.Sort
		f.combatants[i].Sort = s.Sort
	}
	if err := c.q.SetCombatantSorts(c.ctx, db.SetCombatantSortsParams{By: c.userID, EncounterID: f.encounter.ID,
		Ids: ids, Sorts: sorts}); err != nil {
		return err
	}
	now := f.turn()
	if f.encounter.Round == 0 || (now.Sort == turn.Sort && sameID(now.CombatantID, turn.CombatantID)) {
		return nil
	}
	return c.setTurn(f, turn, f.encounter.TurnSeq)
}

func sameID(a, b *uuid.UUID) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func (c *command) setTurn(f *fight, t Turn, seq *int64) error {
	var sort *int32
	if t.Round > 0 {
		s := t.Sort
		sort = &s
	}
	enc, err := c.q.SetEncounterTurn(c.ctx, db.SetEncounterTurnParams{ID: f.encounter.ID, CampaignID: f.encounter.CampaignID,
		Round: t.Round, TurnCombatantID: t.CombatantID, TurnSort: sort, TurnSeq: seq, By: c.userID})
	if err == nil {
		f.encounter = enc
	}
	return err
}

func (c *command) writeCombatant(f *fight, i int) error {
	cb := f.combatants[i]
	row, err := c.q.UpdateCombatant(c.ctx, combatantParams(cb, c.userID))
	if err == nil {
		row.Sort = cb.Sort // the order is written by saveOrder
		f.combatants[i] = row
	}
	return err
}

// combatantParams writes all of a combatant's row but its place in the order.
func combatantParams(cb db.DndVttCombatant, by uuid.UUID) db.UpdateCombatantParams {
	return db.UpdateCombatantParams{ID: cb.ID, EncounterID: cb.EncounterID, Initiative: cb.Initiative,
		InitiativeBonus: cb.InitiativeBonus, Roll: cb.Roll, ReactionUsed: cb.ReactionUsed, HiddenSnapshot: cb.HiddenSnapshot,
		MovedAway: cb.MovedAway, ActionUsed: cb.ActionUsed, BonusActionUsed: cb.BonusActionUsed,
		MovementUsed: cb.MovementUsed, MovementExtra: cb.MovementExtra, Speed: cb.Speed, By: by}
}

// plays: DMs anything; players their characters and the summons those control.
func (c *command) plays(tok TokenRecord) bool {
	return c.who.CanMoveToken(accessToken(tok), c.viewer.Editable)
}

// combatant: one the caller can't see is a 404.
func (c *command) combatant(f *fight, key string) (int, error) {
	var id uuid.UUID
	if present, err := c.f.decode(key, &id, false); err != nil || !present {
		return -1, firstErr(err, httpx.Unprocessable("%s: field required", key))
	}
	i := f.index(id)
	if i < 0 || !c.who.TokenVisible(accessToken(f.tokens[f.combatants[i].TokenID]), c.viewer.Editable) {
		return -1, httpx.NotFound("Combatant %s not found", id)
	}
	return i, nil
}

// Ways to roll initiative: one d20, or two keeping the higher or the lower.
const (
	RollNormal       = "normal"
	RollAdvantage    = "advantage"
	RollDisadvantage = "disadvantage"
)

// rollMode is the command's mode (normal when left out).
func (c *command) rollMode() (string, error) {
	mode := RollNormal
	if _, err := c.f.decode("mode", &mode, false); err != nil {
		return "", err
	}
	return mode, oneOf("mode", mode, RollNormal, RollAdvantage, RollDisadvantage)
}

// roll: d20 plus the sheet's bonus for a character, the DM's for a marker. With advantage or disadvantage,
// two d20s keeping the higher or the lower; the fight keeps both for the event.
func (c *command) roll(f *fight, cb *db.DndVttCombatant, tok TokenRecord, mode string) error {
	return c.rollWith(f, cb, tok, mode, nil)
}

// rollWith is roll with the d20s rolled at the table (rolledInitiative), or nil for the server's.
func (c *command) rollWith(f *fight, cb *db.DndVttCombatant, tok TokenRecord, mode string, rolled []int32) error {
	bonus := cb.InitiativeBonus
	var terms dice.Expression
	if bonus != 0 {
		terms = dice.Expression{numberTerm(int(bonus), "Initiative")}
	}
	// the table's dice, as many as the command's mode asked for (rolledInitiative); a second d20 that only the
	// sheet's mode adds (Poisoned) is the server's
	next := rollD20
	if rolled != nil {
		given := rolled
		next = func() int32 {
			if len(given) == 0 {
				return rollD20()
			}
			n := given[0]
			given = given[1:]
			return n
		}
	}
	var reasons []string
	if tok.CharacterID != nil {
		fromSheet, err := c.initiativeFor(*tok.CharacterID, mode)
		if err != nil {
			return err
		}
		bonus, terms, mode, reasons = fromSheet.bonus, fromSheet.terms, fromSheet.mode, fromSheet.reasons
	}
	d20 := next()
	if mode == RollAdvantage || mode == RollDisadvantage {
		other := next()
		if f.dice == nil {
			f.dice = map[uuid.UUID][2]int32{}
		}
		f.dice[cb.TokenID] = [2]int32{d20, other}
		if (mode == RollAdvantage) == (other > d20) {
			d20 = other
		}
	}
	total := min(max(d20+bonus, -100), 100)
	cb.Roll, cb.Initiative, cb.InitiativeBonus = &d20, &total, bonus
	return c.logInitiative(f, cb, tok, mode, terms, reasons)
}

func (c *command) encounterEvent(typ string, payload any) (Event, error) {
	return c.event(draft{typ: typ, audience: AudienceAll, payload: payload})
}

func (c *command) recordKnown(combatantID *uuid.UUID) error {
	return c.q.RecordKnownCombatants(c.ctx, db.RecordKnownCombatantsParams{By: c.userID, SceneID: c.scene.ID,
		CampaignID: c.scene.CampaignID, CombatantID: combatantID})
}

func (c *command) bonusAllowed(dm bool, tok TokenRecord, bonus int32) error {
	switch {
	case !dm:
		return httpx.Forbidden("only the campaign's DMs set an initiative bonus")
	case tok.CharacterID != nil:
		return httpx.Unprocessable("initiative_bonus: a character's comes from its sheet")
	case bonus < -50 || bonus > 50:
		return httpx.Unprocessable("initiative_bonus must be -50 to 50")
	}
	return nil
}

func (c *command) updatedPayload(f *fight, changed []uuid.UUID, order bool) encounterUpdatedPayload {
	p := encounterUpdatedPayload{EncounterID: f.encounter.ID}
	for _, id := range changed {
		if i := f.index(id); i >= 0 {
			p.Combatants = append(p.Combatants, f.record(f.combatants[i]))
		}
	}
	if order {
		p.Order = f.ids()
	}
	return p
}

// combatantTokensElsewhere adds to tokens those of the fight's combatants that went to another scene through a link:
// the fight spans both, and reads its combatants' tokens wherever they are.
func combatantTokensElsewhere(ctx context.Context, q *db.Queries, enc db.DndVttEncounter, tokens map[uuid.UUID]TokenRecord) error {
	rows, err := q.CombatantTokensElsewhere(ctx, db.CombatantTokensElsewhereParams{EncounterID: enc.ID, SceneID: enc.SceneID})
	if err != nil {
		return err
	}
	for _, row := range rows {
		tokens[row.ID] = tokenRecord(db.SceneTokenRow(row))
	}
	return nil
}
