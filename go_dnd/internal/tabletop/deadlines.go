package tabletop

import (
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Effects counting down while a fight runs (clock.go): a deadline is given when the effect is added or
// the fight starts, a turn ends the ones due (turns.go), and the fight ending makes labels of the rest.

func (c *command) effectTargets(pattern []byte) ([]target, error) {
	campaignID := c.scene.CampaignID
	characters, err := c.q.CharactersWithEffect(c.ctx, db.CharactersWithEffectParams{CampaignID: campaignID, Pattern: pattern})
	if err != nil {
		return nil, err
	}
	tokens, err := c.q.TokensWithEffect(c.ctx, db.TokensWithEffectParams{CampaignID: campaignID, Pattern: pattern})
	if err != nil {
		return nil, err
	}
	out := make([]target, 0, len(characters)+len(tokens))
	for _, id := range characters {
		t, err := c.reload(target{characterID: &id})
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	for _, id := range tokens {
		m, err := c.q.Token(c.ctx, db.TokenParams{ID: id, CampaignID: campaignID})
		if errors.Is(err, pgx.ErrNoRows) {
			continue // on a trashed scene
		}
		if err != nil {
			return nil, err
		}
		out = append(out, target{marker: &m, state: markerPlay(m)})
	}
	return out, nil
}

func (c *command) targetOf(tok TokenRecord) (target, error) {
	if tok.CharacterID != nil {
		id := *tok.CharacterID
		return c.reload(target{characterID: &id})
	}
	m, err := c.q.Token(c.ctx, db.TokenParams{ID: tok.ID, CampaignID: c.scene.CampaignID})
	if err != nil {
		return target{}, err
	}
	return target{marker: &m, state: markerPlay(m)}, nil
}

// giveDeadlines isn't undoable: health.undo takes back the last change made at the table, not this.
func (c *command) giveDeadlines(f *fight, which []db.DndVttCombatant) ([]Event, error) {
	var events []Event
	for _, cb := range which {
		t, err := c.targetOf(f.tokens[cb.TokenID])
		if err != nil {
			return nil, err
		}
		after := t.state
		after.Effects = slices.Clone(t.state.Effects)
		changed := false
		for i, e := range after.Effects {
			rounds, counted := roundsOf(e.Duration)
			if e.Deadline != nil || !counted {
				continue
			}
			d := deadlineFor(f.encounter.ID, rounds, AtStart, f.anchorFor(e.SourceCharacterID), f.turn())
			after.Effects[i].Deadline = &d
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
	return events, nil
}

// effectDeadline: by default the caster's turn, else the current one.
func (c *command) effectDeadline(e *Effect) error {
	at := AtStart
	atGiven, err := c.f.decode("ends_at", &at, false)
	if err != nil {
		return err
	}
	if err := oneOf("ends_at", at, AtStart, AtEnd); err != nil {
		return err
	}
	var on *uuid.UUID
	onGiven, err := c.f.decode("ends_on_combatant_id", &on, true)
	if err != nil {
		return err
	}
	rounds, counted := roundsOf(e.Duration)
	if !counted {
		if atGiven || onGiven {
			return httpx.Unprocessable("ends_at and ends_on_combatant_id are for a duration in rounds or minutes")
		}
		return nil
	}
	f, err := c.loadFight()
	if err != nil {
		return err
	}
	if f == nil {
		if atGiven || onGiven {
			return httpx.Unprocessable("ends_at and ends_on_combatant_id need a fight running on this scene")
		}
		return nil
	}
	anchor := f.anchorFor(e.SourceCharacterID)
	if on != nil {
		i := f.index(*on)
		if i < 0 || !c.who.TokenVisible(accessToken(f.tokens[f.combatants[i].TokenID]), c.viewer.Editable) {
			return httpx.Unprocessable("ends_on_combatant_id: not a combatant in this fight")
		}
		anchor = f.slot(i)
	}
	d := deadlineFor(f.encounter.ID, rounds, at, anchor, f.turn())
	e.Deadline = &d
	return nil
}
