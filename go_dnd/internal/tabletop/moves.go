package tabletop

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// TokensMove moves several tokens at once (a group drag): all of them or none.
const TokensMove = "tokens.move"

// maxMoves is the most tokens one tokens.move takes.
const maxMoves = 50

type tokenMove struct {
	TokenID uuid.UUID
	X, Y    float64
}

// parseMoves reads tokens.move's moves: 1 to maxMoves of {token_id, x, y}, each token once.
func parseMoves(f fields) ([]tokenMove, error) {
	var entries []map[string]json.RawMessage
	present, err := f.decode("moves", &entries, false)
	if err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("moves: field required"))
	}
	if len(entries) == 0 || len(entries) > maxMoves {
		return nil, httpx.Unprocessable("moves: 1 to %d tokens", maxMoves)
	}
	moves := make([]tokenMove, len(entries))
	seen := make(map[uuid.UUID]bool, len(entries))
	for i, entry := range entries {
		if entry == nil {
			return nil, httpx.Unprocessable("moves[%d] must be an object", i)
		}
		for key := range entry {
			if key != "token_id" && key != "x" && key != "y" {
				return nil, httpx.Unprocessable("moves[%d].%s: extra field not permitted", i, key)
			}
		}
		move := &moves[i]
		for _, part := range []struct {
			key string
			dst any
		}{{"token_id", &move.TokenID}, {"x", &move.X}, {"y", &move.Y}} {
			present, err := fields(entry).decode(part.key, part.dst, false)
			if err != nil || !present {
				return nil, inMove(i, firstErr(err, httpx.Unprocessable("%s: field required", part.key)))
			}
		}
		if seen[move.TokenID] {
			return nil, httpx.Unprocessable("moves[%d]: token %s is in moves twice", i, move.TokenID)
		}
		seen[move.TokenID] = true
	}
	return moves, nil
}

// moveMany is tokens.move. The command's transaction makes it all or nothing: one token the caller can't
// move, or that doesn't fit there, refuses them all. Each viewer gets a token.moved for each token they see.
func (c *command) moveMany() ([]Event, error) {
	moves, err := parseMoves(c.f)
	if err != nil {
		return nil, err
	}
	events := make([]Event, 0, len(moves))
	for i, move := range moves {
		t, err := c.tokenByID(move.TokenID)
		if err != nil {
			return nil, inMove(i, err)
		}
		sight := tokenAccess(t)
		if err := c.who.RequireMoveToken(sight, c.viewer.Editable); err != nil {
			return nil, inMove(i, err)
		}
		if err := fits(c.scene, move.X, move.Y, t.SizeCells); err != nil {
			return nil, inMove(i, err)
		}
		if err := c.q.MoveToken(c.ctx, db.MoveTokenParams{ID: t.ID, CampaignID: t.CampaignID, X: move.X, Y: move.Y, By: c.userID}); err != nil {
			return nil, err
		}
		// before its move: the answer's seq is the last move's, which the mover's stream gets
		entered, err := c.trapsEntered(t.ID, &[3]float64{t.X, t.Y, t.SizeCells}, move.X, move.Y, t.SizeCells)
		if err != nil {
			return nil, err
		}
		events = append(events, entered...)
		e, err := c.event(draft{typ: TokenMoved, audience: tokenAudience(sight),
			payload: movePayload{TokenID: t.ID, X: move.X, Y: move.Y, Sight: sightOf(sight)}})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// inMove names the move an error is about, keeping its status.
func inMove(i int, err error) error {
	var answer *httpx.Error
	if !errors.As(err, &answer) {
		return err
	}
	named := *answer
	named.Detail = fmt.Sprintf("moves[%d]: %s", i, answer.Detail)
	return &named
}
