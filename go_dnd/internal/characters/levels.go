package characters

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
)

// A character's class levels.

// PutCharacterLevel is PUT /characters/{entity_id}/levels/{level}: plan a level or change one.
// Levels are contiguous from 1, and every level has the same class (change it with PATCH class_id).
// hp_method average (the default from the rules) or manual with hp_value; rolled comes from the
// HP roll route.
func (h *CharacterRoutes) PutCharacterLevel(w http.ResponseWriter, r *http.Request, id api.EntityId, level int, _ api.PutCharacterLevelParams) {
	f, err := readFields(r, "class_id", "hp_method", "hp_value")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.write(w, r, id, access.EditBuild, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		if err := checkLevel("level", int32(level)); err != nil {
			return change{}, err
		}
		row, err := q.GetCharacter(ctx, id)
		if err != nil {
			return change{}, err
		}
		ruleSet, _, err := effectiveRules(ctx, q, row.DndCharacter, row.CampaignID)
		if err != nil {
			return change{}, err
		}
		top, err := q.TopLevel(ctx, id)
		if err != nil {
			return change{}, err
		}
		if int32(level) > top+1 {
			return change{}, httpx.Unprocessable("level %d: plan level %d first (levels go up one at a time)", level, top+1)
		}
		existing, err := q.GetLevel(ctx, db.GetLevelParams{CharacterID: id, Level: int32(level)})
		isNew := errors.Is(err, pgx.ErrNoRows)
		if err != nil && !isNew {
			return change{}, err
		}
		var classID uuid.UUID
		if present, err := f.decode("class_id", &classID, false); err != nil {
			return change{}, err
		} else if !present {
			if isNew {
				return change{}, httpx.Unprocessable("class_id: field required")
			}
			classID = existing.ClassID
		}
		if isNew || classID != existing.ClassID {
			if err := checkClass(ctx, q, ruleSet, classID); err != nil {
				return change{}, err
			}
		}
		if _, err := q.OtherClass(ctx, db.OtherClassParams{CharacterID: id, Level: int32(level), ClassID: classID}); err == nil {
			return change{}, httpx.Unprocessable("class_id: every level has the same class until multiclassing; change it with PATCH class_id")
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return change{}, err
		}
		method := ruleSet.HPDefault
		var value *int32
		if !isNew {
			method, value = existing.HpMethod, existing.HpValue
		}
		if method == "rolled" && isNew {
			method = "average" // a roll comes from the HP roll route
		}
		if present, err := f.decode("hp_method", &method, false); err != nil {
			return change{}, err
		} else if present {
			switch {
			case method == "rolled":
				return change{}, httpx.Unprocessable("hp_method: rolled HP comes from the HP roll route")
			case method != "average" && method != "manual":
				return change{}, httpx.Unprocessable("hp_method must be average or manual")
			case !contains(ruleSet.HPMethods, method):
				return change{}, httpx.Unprocessable("hp_method: the rules don't allow %s HP", method)
			}
			if method == "average" {
				value = nil
			}
		}
		if _, err := f.decode("hp_value", &value, true); err != nil {
			return change{}, err
		}
		if method == "manual" && value == nil && level > 1 {
			return change{}, httpx.Unprocessable("hp_value: manual HP needs a value")
		}
		if value != nil && *value < 1 {
			return change{}, httpx.Unprocessable("hp_value must be at least 1")
		}
		saved, err := q.UpsertLevel(ctx, db.UpsertLevelParams{CharacterID: id, Level: int32(level), ClassID: classID,
			HpMethod: method, HpValue: value, UserID: &userID})
		if err != nil {
			return change{}, err
		}
		c := change{action: "level.set", entity: "character_level", entityID: &saved.ID,
			after: map[string]any{"level": level, "class_id": classID, "hp_method": method, "hp_value": value}}
		if !isNew {
			c.before = map[string]any{"level": level, "class_id": existing.ClassID, "hp_method": existing.HpMethod, "hp_value": existing.HpValue}
		}
		return c, nil
	})
}

// DeleteCharacterLevel is DELETE /characters/{entity_id}/levels/{level}: only the top planned level
// (lowering current_level is how you level down without losing the plan).
func (h *CharacterRoutes) DeleteCharacterLevel(w http.ResponseWriter, r *http.Request, id api.EntityId, level int, _ api.DeleteCharacterLevelParams) {
	h.write(w, r, id, access.EditBuild, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		top, err := q.TopLevel(ctx, id)
		if err != nil {
			return change{}, err
		}
		if int32(level) != top {
			if top == 0 || int32(level) > top {
				return change{}, httpx.NotFound("Level %d isn't planned", level)
			}
			return change{}, httpx.Unprocessable("only the top planned level (%d) can be removed", top)
		}
		existing, err := q.GetLevel(ctx, db.GetLevelParams{CharacterID: id, Level: int32(level)})
		if err != nil {
			return change{}, err
		}
		if err := q.DeleteLevel(ctx, db.DeleteLevelParams{CharacterID: id, Level: int32(level)}); err != nil {
			return change{}, err
		}
		return change{action: "level.remove", entity: "character_level", entityID: &existing.ID,
			before: map[string]any{"level": level, "class_id": existing.ClassID, "hp_method": existing.HpMethod, "hp_value": existing.HpValue}}, nil
	})
}
