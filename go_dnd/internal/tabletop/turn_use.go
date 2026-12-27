package tabletop

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// A combatant's turn (docs/vtt/lld-dnd.md, "Actions and movement on a turn"): its action and bonus action used, the
// feet it moved and was given more (a Dash, the DM's extra), against its speed. Cleared at the start of its turn as
// its reaction is; a cast or an action marks them, its player or a DM sets them by hand. Using one twice warns.

// TurnUse is what a combatant used this turn, as records and views carry it.
type TurnUse struct {
	ActionUsed      bool `json:"action_used"`
	BonusActionUsed bool `json:"bonus_action_used"`
	// feet moved this turn, and feet added to its speed
	MovementUsed  int32 `json:"movement_used"`
	MovementExtra int32 `json:"movement_extra"`
	// walking speed in feet; absent while not known
	Speed *int32 `json:"speed,omitempty"`
}

func turnUseOf(cb db.DndVttCombatant) TurnUse {
	return TurnUse{ActionUsed: cb.ActionUsed, BonusActionUsed: cb.BonusActionUsed, MovementUsed: cb.MovementUsed,
		MovementExtra: cb.MovementExtra, Speed: cb.Speed}
}

// turnCleared is what a turn's start cleared, for turn.previous.
type turnCleared struct {
	CombatantID     uuid.UUID `json:"combatant_id"`
	ActionUsed      bool      `json:"action_used"`
	BonusActionUsed bool      `json:"bonus_action_used"`
	MovementUsed    int32     `json:"movement_used"`
	MovementExtra   int32     `json:"movement_extra"`
}

// maxFeet is the most a turn's movement may count, whatever the speed.
const maxFeet = 10000

// startTurn clears what the combatant used on its last turn and reads its speed again: what was cleared (nil when
// nothing was used), and whether its row changed.
func (c *command) startTurn(f *fight, i int) (*turnCleared, bool, error) {
	cb := &f.combatants[i]
	before := turnCleared{CombatantID: cb.ID, ActionUsed: cb.ActionUsed, BonusActionUsed: cb.BonusActionUsed,
		MovementUsed: cb.MovementUsed, MovementExtra: cb.MovementExtra}
	speed, err := c.speedOf(f.tokens[cb.TokenID])
	if err != nil {
		return nil, false, err
	}
	used := before.ActionUsed || before.BonusActionUsed || before.MovementUsed > 0 || before.MovementExtra > 0
	if !used && sameInt(cb.Speed, speed) {
		return nil, false, nil
	}
	cb.ActionUsed, cb.BonusActionUsed, cb.MovementUsed, cb.MovementExtra, cb.Speed = false, false, 0, 0, speed
	if err := c.writeCombatant(f, i); err != nil {
		return nil, false, err
	}
	if !used {
		return nil, true, nil
	}
	return &before, true, nil
}

// restoreTurn puts back what a turn's start cleared (turn.previous).
func (c *command) restoreTurn(f *fight, cleared *turnCleared) (bool, error) {
	if cleared == nil {
		return false, nil
	}
	i := f.index(cleared.CombatantID)
	if i < 0 {
		return false, nil
	}
	cb := &f.combatants[i]
	cb.ActionUsed, cb.BonusActionUsed = cleared.ActionUsed, cleared.BonusActionUsed
	cb.MovementUsed, cb.MovementExtra = cleared.MovementUsed, cleared.MovementExtra
	return true, c.writeCombatant(f, i)
}

// speedOf is a token's walking speed in feet: its character's sheet, or its catalog monster's stat block; nil when
// neither says.
func (c *command) speedOf(tok TokenRecord) (*int32, error) {
	switch {
	case tok.CharacterID != nil && c.stats != nil:
		stats, err := c.stats(c.ctx, *tok.CharacterID)
		if err != nil {
			return nil, err
		}
		// no species yet: the sheet has no speed (a Grappled 0 is a speed)
		if !stats.HasSpeed {
			return nil, nil
		}
		speed := int32(max(stats.Speed, 0))
		return &speed, nil
	case tok.MonsterID != nil:
		speed, err := c.q.MonsterSpeed(c.ctx, *tok.MonsterID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && speed <= 0) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &speed, nil
	}
	return nil, nil
}

// fightCombatant is the combatant a target fights as in this scene's fight: a character's token, or the marker.
func (c *command) fightCombatant(t target) (*fight, int, error) {
	f, err := c.loadFight()
	if err != nil || f == nil {
		return nil, -1, err
	}
	if t.marker != nil {
		return f, f.ofToken(t.marker.ID), nil
	}
	i := slices.IndexFunc(f.combatants, func(cb db.DndVttCombatant) bool {
		ch := f.tokens[cb.TokenID].CharacterID
		return ch != nil && *ch == *t.characterID
	})
	return f, i, nil
}

// markUse marks what the target used (a cast, an action) on its combatant in this scene's fight, warning when it's
// used already: the combatant's encounter.updated, or nothing outside a fight.
func (c *command) markUse(t target, uses string) ([]Event, error) {
	if uses != UsesAction && uses != UsesBonusAction && uses != UsesReaction {
		return nil, nil
	}
	f, i, err := c.fightCombatant(t)
	if err != nil || i < 0 || f.encounter.Round == 0 {
		return nil, err
	}
	cb := &f.combatants[i]
	flag, label := &cb.ActionUsed, "Action"
	switch uses {
	case UsesBonusAction:
		flag, label = &cb.BonusActionUsed, "Bonus action"
	case UsesReaction:
		flag, label = &cb.ReactionUsed, "Reaction"
	}
	if *flag {
		c.warnings = append(c.warnings, label+" already used this turn")
		return nil, nil
	}
	*flag = true
	if err := c.writeCombatant(f, i); err != nil {
		return nil, err
	}
	e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, []uuid.UUID{cb.ID}, false))
	return []Event{e}, err
}

// takeAction is action.take: a standard action (action, the edition's codes) as an action or a bonus action (a
// Rogue's Cunning Action), or a feature or a monster's action (feature, with its entry's key) as what it takes. It marks what it used; Dash adds the speed for the turn, Dodge gives Dodging until the
// start of its next turn, Disengage gives Disengaged until the end of this one.
func (c *command) takeAction() ([]Event, error) {
	t, err := c.target()
	if err != nil {
		return nil, err
	}
	if err := c.requireFull(t); err != nil {
		return nil, err
	}
	var code string
	if present, err := c.f.decode("action", &code, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("action: field required"))
	}
	if !knownAction(code) && code != ActionFeature && code != ActionItem {
		return nil, httpx.Unprocessable("action: not a standard action (%s), nor feature or item", code)
	}
	uses := UsesAction
	if _, err := c.f.decode("uses", &uses, false); err != nil {
		return nil, err
	}
	if err := oneOf("uses", uses, UsesAction, UsesBonusAction, UsesReaction); err != nil {
		return nil, err
	}
	// a list's entry (an attack, a feature) is remembered by its own key
	key := uses + ":" + code
	if c.f.has("entry_key") {
		if _, err := c.f.decode("entry_key", &key, false); err != nil {
			return nil, err
		}
		if !actionKey.MatchString(key) {
			return nil, httpx.Unprocessable("entry_key: an entry's key from the action lists")
		}
	} else if code == ActionFeature || code == ActionItem {
		return nil, httpx.Unprocessable("entry_key: field required for a feature or an item")
	}
	events, err := c.markUse(t, uses)
	if err != nil {
		return nil, err
	}
	if t.characterID != nil {
		if err := c.usedAction(*t.characterID, key); err != nil {
			return nil, err
		}
		if code == ActionItem {
			used, err := c.useItem(*t.characterID, key)
			if err != nil {
				return nil, err
			}
			events = append(events, used...)
		}
	}
	if err := c.logAction(t, code, uses, key); err != nil {
		return nil, err
	}
	f, i, err := c.fightCombatant(t)
	if err != nil || i < 0 || f.encounter.Round == 0 {
		return events, err
	}
	switch code {
	case ActionDash:
		cb := &f.combatants[i]
		speed, err := c.speedOf(f.tokens[cb.TokenID])
		if err != nil {
			return nil, err
		}
		if speed == nil {
			c.warnings = append(c.warnings, "Its speed isn't known: set its movement by hand")
			return events, nil
		}
		cb.Speed, cb.MovementExtra = speed, min(cb.MovementExtra+*speed, maxFeet)
		if err := c.writeCombatant(f, i); err != nil {
			return nil, err
		}
		e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, []uuid.UUID{cb.ID}, false))
		return append(events, e), err
	case ActionDodge, ActionDisengage:
		e, err := c.actionEffect(t, f, i, code)
		return append(events, e...), err
	}
	return events, nil
}

func knownAction(code string) bool {
	for _, list := range standardActions {
		if slices.ContainsFunc(list, func(a standardAction) bool { return a.code == code }) {
			return true
		}
	}
	return false
}

// actionEffect is Dodge's or Disengage's effect on the target, timed by its turn.
func (c *command) actionEffect(t target, f *fight, i int, code string) ([]Event, error) {
	slot := f.slot(i)
	now := f.turn()
	d := Deadline{EncounterID: f.encounter.ID, CombatantID: &slot.ID}
	e := Effect{ID: uuid.New(), Kind: EffectCustom, Polarity: PolarityGood, Visibility: VisibleAll, AddedBy: c.userID,
		AddedAt: httpx.Timestamp(time.Now()), Duration: &Duration{Amount: 1, Unit: "rounds"}, Deadline: &d}
	switch code {
	case ActionDodge:
		// the start of its next turn: next round's, or this one's when its turn is still to come
		e.Name, d.At, d.Round = "Dodging", AtStart, now.Round+1
		if now.ahead(*slot) {
			d.Round = now.Round
		}
	default:
		// the end of this turn, or of its turn still to come this round
		e.Name, d.At, d.Round = "Disengaged", AtEnd, now.Round
	}
	list, err := withEffect(t.state.Effects, e)
	if err != nil {
		return nil, err
	}
	after := t.state
	after.Effects = list
	ev, err := c.save(t, after)
	return []Event{ev}, err
}

// updateTurnUse is combatant.update's action_used, bonus_action_used, movement_used and movement_extra: by its
// player or a DM, for what they call out (a shove, standing up the rules can't tell).
func (c *command) updateTurnUse(cb *db.DndVttCombatant) error {
	for _, flag := range []struct {
		key string
		dst *bool
	}{{"action_used", &cb.ActionUsed}, {"bonus_action_used", &cb.BonusActionUsed}} {
		if _, err := c.f.decode(flag.key, flag.dst, false); err != nil {
			return err
		}
	}
	for _, feet := range []struct {
		key string
		dst *int32
	}{{"movement_used", &cb.MovementUsed}, {"movement_extra", &cb.MovementExtra}} {
		if _, err := c.f.decode(feet.key, feet.dst, false); err != nil {
			return err
		}
		if *feet.dst < 0 || *feet.dst > maxFeet {
			return httpx.Unprocessable("%s must be 0 to %d feet", feet.key, maxFeet)
		}
	}
	return nil
}

// dropTurnAreas takes the shapes of spells with no duration off the fight's scene as its turn moves on.
func (c *command) dropTurnAreas() ([]Event, error) {
	areas, err := c.q.TurnAreas(c.ctx, db.TurnAreasParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID})
	if err != nil {
		return nil, err
	}
	events := make([]Event, 0, len(areas))
	for _, a := range areas {
		e, err := c.dropArea(a)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// feetLeft is a combatant's movement left this turn; nil when its speed isn't known.
func feetLeft(cb db.DndVttCombatant) *int32 {
	if cb.Speed == nil {
		return nil
	}
	left := *cb.Speed + cb.MovementExtra - cb.MovementUsed
	return &left
}

func feetText(n int32) string { return fmt.Sprintf("%d ft", n) }
