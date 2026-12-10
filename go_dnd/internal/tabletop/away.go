package tabletop

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Away tokens (docs/vtt/lld-dnd.md, "Away tokens"): in a split party a character's token stays where its player
// left it. It's away while none of the players who play it is on its scene (dnd_vtt.character_players_at), the
// same for every viewer; DMs also get where those players are.

// TokenAway: tokens went away or came back, on the event's scene (payload {tokens: [{token_id, away, away_in}]};
// away_in DMs only), as players move between scenes.
const TokenAway = "token.away"

type awayChange struct {
	TokenID uuid.UUID `json:"token_id"`
	Away    bool      `json:"away"`
	// DMs only: the scenes its players are on
	AwayIn []uuid.UUID `json:"away_in,omitempty"`
	Sight  *tokenSight `json:"sight,omitempty"`
}

type awayPayload struct {
	Tokens []awayChange `json:"tokens"`
}

// isAway: playersAt is nil for a token nobody plays, or a DM does, which never looks away.
func isAway(playersAt []uuid.UUID, sceneID uuid.UUID) bool {
	return playersAt != nil && !slices.Contains(playersAt, sceneID)
}

// playedTokens is every token a character plays, by id: read before players move, for awayEvents after.
func playedTokens(ctx context.Context, q *db.Queries, campaignID uuid.UUID) (map[uuid.UUID]db.PlayedTokensRow, error) {
	rows, err := q.PlayedTokens(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]db.PlayedTokensRow, len(rows))
	for _, row := range rows {
		out[row.ID] = row
	}
	return out, nil
}

// awayChanged, after players moved: token.away for what changed since before, and the combatants of tokens whose
// players came back out of the tracker's Away section.
func awayChanged(ctx context.Context, q *db.Queries, who access.Campaign, st db.LockTableStateRow, by uuid.UUID,
	before map[uuid.UUID]db.PlayedTokensRow, stats StatsFunc) ([]Event, error) {
	events, back, err := awayEvents(ctx, q, who.ID, by, before)
	if err != nil {
		return nil, err
	}
	scenes := make([]uuid.UUID, 0, len(back))
	for sceneID := range back {
		scenes = append(scenes, sceneID)
	}
	slices.SortFunc(scenes, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	for _, sceneID := range scenes {
		scene, err := liveScene(ctx, q, who.ID, sceneID)
		if err != nil {
			return nil, err
		}
		c, err := newCommand(ctx, q, who, st, scene, by, nil, fields{}, stats)
		if err != nil {
			return nil, err
		}
		fought, err := c.backInFight(back[sceneID])
		if err != nil {
			return nil, err
		}
		events = append(events, fought...)
	}
	return events, nil
}

// awayEvents logs token.away for the tokens whose away (or, while away, where their players are) changed since
// before, one event per scene so each goes only to those on it. back: by scene, the tokens whose players came back.
func awayEvents(ctx context.Context, q *db.Queries, campaignID, by uuid.UUID,
	before map[uuid.UUID]db.PlayedTokensRow) ([]Event, map[uuid.UUID][]uuid.UUID, error) {
	rows, err := q.PlayedTokens(ctx, campaignID)
	if err != nil {
		return nil, nil, err
	}
	back := map[uuid.UUID][]uuid.UUID{}
	var events []Event
	var scene *uuid.UUID
	var changes []awayChange
	var sights []access.Token
	flush := func() error {
		if len(changes) == 0 {
			return nil
		}
		e, err := appendEvent(ctx, q, campaignID, by, nil, draft{typ: TokenAway, audience: tokenAudience(sights...),
			sceneID: scene, payload: awayPayload{Tokens: changes}})
		events = append(events, e)
		changes, sights = nil, nil
		return err
	}
	for _, row := range rows {
		if scene == nil || *scene != row.SceneID {
			if err := flush(); err != nil {
				return nil, nil, err
			}
			sceneID := row.SceneID
			scene = &sceneID
		}
		was, known := before[row.ID]
		away := isAway(row.PlayersAt, row.SceneID)
		// a token placed meanwhile came with its away already
		if !known || (isAway(was.PlayersAt, was.SceneID) == away && (!away || slices.Equal(was.PlayersAt, row.PlayersAt))) {
			continue
		}
		at := access.Token{ID: row.ID, Layer: row.Layer, CharacterID: row.CharacterID,
			ControllerCharacterID: row.ControllerCharacterID, SeenBy: row.SeenBy}
		change := awayChange{TokenID: row.ID, Away: away, Sight: sightOf(at)}
		if away {
			change.AwayIn = row.PlayersAt
		} else {
			back[row.SceneID] = append(back[row.SceneID], row.ID)
		}
		changes, sights = append(changes, change), append(sights, at)
	}
	if err := flush(); err != nil {
		return nil, nil, err
	}
	return events, back, nil
}

// awayEvent is token.away as v may see it: the tokens they see, and where the players are for DMs only.
func (v *Viewer) awayEvent(e Event) (awayPayload, bool) {
	var p awayPayload
	if json.Unmarshal(e.Payload, &p) != nil {
		return p, false
	}
	shown := awayPayload{Tokens: []awayChange{}}
	for _, change := range p.Tokens {
		if !v.Campaign.TokenVisible(change.Sight.token(change.TokenID), v.Editable) {
			continue
		}
		change.Sight = nil
		if !v.DM() {
			change.AwayIn = nil
		}
		shown.Tokens = append(shown.Tokens, change)
	}
	return shown, len(shown.Tokens) > 0
}

// backFromAway: out of the tracker's Away section, asked for initiative again, to take its place in the order.
func backFromAway(cb *db.DndVttCombatant) {
	cb.MovedAway, cb.Initiative, cb.Roll = false, nil, nil
}

// backInFight brings the combatants of tokens whose players came back to this scene out of Away: one
// encounter.updated, when any were there.
func (c *command) backInFight(tokenIDs []uuid.UUID) ([]Event, error) {
	f, err := c.loadFight()
	if err != nil || f == nil {
		return nil, err
	}
	before := f.slots()
	var back []uuid.UUID
	for _, tokenID := range tokenIDs {
		i := f.ofToken(tokenID)
		if i < 0 || !f.combatants[i].MovedAway {
			continue
		}
		id := f.combatants[i].ID
		backFromAway(&f.combatants[i])
		if err := c.writeCombatant(f, i); err != nil {
			return nil, err
		}
		f.place(i)
		back = append(back, id)
	}
	if len(back) == 0 {
		return nil, nil
	}
	if err := c.saveOrder(f, before); err != nil {
		return nil, err
	}
	e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, back, true))
	return []Event{e}, err
}

// AwaySnapshot is where a campaign's played tokens stood before a change to who plays them (an editor added or
// removed, a character changing hands).
type AwaySnapshot struct {
	tokens map[uuid.UUID]db.PlayedTokensRow
}

// AwayBefore takes the snapshot, in tx, before the change; AwayAfter logs what it changed.
func (t *Table) AwayBefore(ctx context.Context, tx pgx.Tx, campaignID uuid.UUID) (AwaySnapshot, error) {
	tokens, err := playedTokens(ctx, db.New(tx), campaignID)
	return AwaySnapshot{tokens: tokens}, err
}

// AwayAfter logs token.away, in tx, for the tokens whose away changed since before: a new editor on its scene
// brings it back, the last one leaving makes it away. Publish the result after commit. A combatant coming back
// keeps its initiative here (only a player moving brings it out of the tracker's Away section).
func (t *Table) AwayAfter(ctx context.Context, tx pgx.Tx, campaignID, by uuid.UUID, before AwaySnapshot) ([]Event, error) {
	events, _, err := awayEvents(ctx, db.New(tx), campaignID, by, before.tokens)
	return events, err
}
