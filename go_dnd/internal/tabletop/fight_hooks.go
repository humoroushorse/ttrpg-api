package tabletop

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// tokenLayerChanged: hidden, players who knew it keep what they last saw; revealed, the players on the
// scene know it. Nil when the token isn't in a fight.
func (c *command) tokenLayerChanged(before, after TokenRecord) (*Event, error) {
	cb, err := c.q.TokenCombatant(c.ctx, after.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cb.HiddenSnapshot = nil
	if accessToken(after).HiddenFromPlayers() {
		if cb.HiddenSnapshot, err = json.Marshal(combatantSnapshot(cb, before, c.table)); err != nil {
			return nil, err
		}
	}
	row, err := c.q.UpdateCombatant(c.ctx, combatantParams(cb, c.userID))
	if err != nil {
		return nil, err
	}
	if !accessToken(after).HiddenFromPlayers() {
		if err := c.recordKnown(&row.ID); err != nil {
			return nil, err
		}
	}
	// on the fight's scene, which a token gone through a link isn't on
	fights, err := c.q.TokenCombatants(c.ctx, []uuid.UUID{after.ID})
	if err != nil || len(fights) == 0 {
		return nil, err
	}
	sceneID := fights[0].SceneID
	e, err := appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, draft{typ: EncounterUpdated,
		audience: AudienceAll, sceneID: &sceneID, payload: encounterUpdatedPayload{EncounterID: row.EncounterID,
			Combatants: []CombatantRecord{combatantRecord(row, after)}}})
	return &e, err
}

// tokenLeavingFight: players who knew it hidden aren't told the token went, so they're told this.
func tokenLeavingFight(ctx context.Context, q *db.Queries, campaignID, by uuid.UUID, commandID *uuid.UUID, tokenIDs []uuid.UUID) ([]Event, error) {
	if len(tokenIDs) == 0 {
		return nil, nil
	}
	rows, err := q.TokenCombatants(ctx, tokenIDs)
	if err != nil {
		return nil, err
	}
	var events []Event
	for _, r := range rows {
		sceneID := r.SceneID
		e, err := appendEvent(ctx, q, campaignID, by, commandID, draft{typ: EncounterUpdated, audience: AudienceAll,
			sceneID: &sceneID, payload: encounterUpdatedPayload{EncounterID: r.EncounterID, Removed: []uuid.UUID{r.ID}}})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// noteDown: markers only; characters keep their turns for death saves.
func (c *command) noteDown(t target, after PlayState) error {
	if t.marker == nil {
		return nil
	}
	was, now := t.state.hp(), after.hp()
	if was == nil || now == nil || *was <= 0 || *now > 0 {
		return nil
	}
	cb, err := c.q.TokenCombatant(c.ctx, t.marker.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	payload, err := json.Marshal(combatantDownPayload{CombatantID: cb.ID, TokenID: t.marker.ID})
	if err != nil {
		return err
	}
	sceneID := t.marker.SceneID
	userID := c.userID
	c.live = append(c.live, Event{CampaignID: c.scene.CampaignID, SceneID: &sceneID, Type: CombatantDown,
		Audience: AudienceDMs, Payload: payload, ActorID: &userID, CreatedAt: time.Now().UTC()})
	return nil
}

// endFights: before a scene is reset or trashed.
func endFights(ctx context.Context, q *db.Queries, who access.Campaign, st db.LockTableStateRow, campaignID, userID uuid.UUID,
	stats StatsFunc, sceneIDs []uuid.UUID) ([]Event, error) {
	encounters, err := q.SceneEncounters(ctx, db.SceneEncountersParams{CampaignID: campaignID, SceneIds: sceneIDs})
	if err != nil || len(encounters) == 0 {
		return nil, err
	}
	var events []Event
	for _, enc := range encounters {
		scene, err := liveScene(ctx, q, campaignID, enc.SceneID)
		if err != nil {
			return nil, err
		}
		c, err := newCommand(ctx, q, who, st, scene, userID, nil, fields{}, stats)
		if err != nil {
			return nil, err
		}
		f, err := c.loadFight()
		if err != nil {
			return nil, err
		}
		if f == nil {
			continue
		}
		ended, err := c.endFight(f)
		if err != nil {
			return nil, err
		}
		events = append(events, ended...)
	}
	return events, nil
}
