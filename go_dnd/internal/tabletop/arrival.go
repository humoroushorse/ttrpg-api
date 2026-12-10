package tabletop

import (
	"context"
	"slices"

	"github.com/google/uuid"

	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Characters arriving on a scene: the DM's "Place the party", and with arrival "auto", a player shown a
// scene (everyone, or one player moved there). Each character with no token on the scene gets one in
// its arrival zone; one that has a token keeps it where it was left. Inside the caller's write
// transaction, after lock.

// placeCharacters adds a token for each of characterIDs with none on the scene yet, nearest the middle of
// the scene's arrival zone (or the scene's middle), and returns their token.added events. Characters
// that don't fit stay off the scene. Medium for now: the sheet's size (Large, Tiny) comes later.
func placeCharacters(ctx context.Context, q *db.Queries, scene db.DndVttScene, characterIDs []uuid.UUID,
	by uuid.UUID, commandID *uuid.UUID) ([]Event, error) {
	if len(characterIDs) == 0 {
		return nil, nil
	}
	rows, err := q.SceneTokens(ctx, scene.ID)
	if err != nil {
		return nil, err
	}
	here := map[uuid.UUID]bool{}
	cells := newOccupancy(int(scene.WidthCells), int(scene.HeightCells))
	for _, t := range rows {
		if t.CharacterID != nil {
			here[*t.CharacterID] = true
		}
		cells.add(t.X, t.Y, t.SizeCells)
	}
	zone, err := arrivalZone(ctx, q, scene)
	if err != nil {
		return nil, err
	}
	// in a steady order, so the same party lands the same way
	ids := slices.Clone(characterIDs)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	var events []Event
	for _, id := range ids {
		if here[id] {
			continue
		}
		x, y, ok := cells.spotIn(zone, 1)
		if !ok {
			break // the scene is full
		}
		row, err := q.AddToken(ctx, db.AddTokenParams{CampaignID: scene.CampaignID, SceneID: scene.ID, Kind: "character",
			CharacterID: &id, Disposition: "party", X: float64(x), Y: float64(y), SizeCells: 1, Layer: "tokens", By: by})
		if err != nil {
			return nil, err
		}
		full, err := q.SceneToken(ctx, db.SceneTokenParams{ID: row.ID, CampaignID: scene.CampaignID})
		if err != nil {
			return nil, err
		}
		e, err := appendEvent(ctx, q, scene.CampaignID, by, commandID, draft{typ: TokenAdded, audience: AudienceAll,
			sceneID: &scene.ID, payload: tokenPayload{Token: tokenRecord(full)}})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
		cells.add(float64(x), float64(y), 1)
		here[id] = true
	}
	return events, nil
}

// partyOf is the campaign's live characters; owned by member when member isn't nil.
func partyOf(ctx context.Context, q *db.Queries, campaignID uuid.UUID, member *uuid.UUID) ([]uuid.UUID, error) {
	// the editors query lists every live character with its owner; the caller doesn't matter here
	rows, err := q.CampaignCharacterEditors(ctx, db.CampaignCharacterEditorsParams{CampaignID: campaignID, UserID: uuid.Nil})
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, r := range rows {
		if member == nil || r.OwnerID == *member {
			out = append(out, r.CharacterID)
		}
	}
	return out, nil
}
