package characters

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
	"github.com/humoroushorse/go_dnd/internal/sheet"
)

// A character's modifiers: boons and banes a DM or player adds by hand.

type modifierValues struct {
	label     string
	note      *string
	target    string
	op        string
	value     []byte
	fromLevel *int32
	active    bool
	addedAs   string
}

func readModifier(f fields, cur modifierValues, full bool) (modifierValues, error) {
	if full {
		for _, key := range []string{"label", "target", "op", "value"} {
			if _, ok := f[key]; !ok {
				return cur, httpx.Unprocessable("%s: field required", key)
			}
		}
	}
	if _, err := f.decode("label", &cur.label, false); err != nil {
		return cur, err
	}
	if cur.label = strings.TrimSpace(cur.label); cur.label == "" {
		return cur, httpx.Unprocessable("label can't be empty")
	}
	var err error
	if cur.note, err = optionalText(f, "note", cur.note); err != nil {
		return cur, err
	}
	_, targetSent := f["target"]
	_, opSent := f["op"]
	if _, err := f.decode("target", &cur.target, false); err != nil {
		return cur, err
	}
	if _, err := f.decode("op", &cur.op, false); err != nil {
		return cur, err
	}
	if targetSent || opSent { // a row from before these checks may still be switched off or relabelled
		ops := sheet.ModifierOps(cur.target)
		if ops == nil {
			return cur, httpx.Unprocessable("target %q isn't one the sheet applies (ac, ability:str, saving_throw:dex, ability_check:stealth, speed:walk, hp:max, ...)", cur.target)
		}
		if !slices.Contains(ops, cur.op) {
			return cur, httpx.Unprocessable("op %q does nothing to %s: use one of %s", cur.op, cur.target, strings.Join(ops, ", "))
		}
	}
	if raw, ok := f["value"]; ok {
		if isNull(raw) || !json.Valid(raw) {
			return cur, httpx.Unprocessable("value must be JSON (2, -1, {\"dice\": \"1d4\"}, ...)")
		}
		cur.value = raw
	}
	if _, err := f.decode("from_level", &cur.fromLevel, true); err != nil {
		return cur, err
	}
	if cur.fromLevel != nil {
		if err := checkLevel("from_level", *cur.fromLevel); err != nil {
			return cur, err
		}
	}
	if _, err := f.decode("active", &cur.active, false); err != nil {
		return cur, err
	}
	if _, err := f.decode("added_as", &cur.addedAs, false); err != nil {
		return cur, err
	}
	if cur.addedAs != "player" && cur.addedAs != "dm" {
		return cur, httpx.Unprocessable("added_as must be player or dm")
	}
	return cur, nil
}

var modifierFields = []string{"label", "note", "target", "op", "value", "from_level", "active", "added_as"}

// CreateCharacterModifier is POST /characters/{entity_id}/modifiers: a boon or bane ("+1 AC, DM's
// blessing"). The hard limits still apply on the sheet (scores stay 1-30).
func (h *CharacterRoutes) CreateCharacterModifier(w http.ResponseWriter, r *http.Request, id api.EntityId, _ api.CreateCharacterModifierParams) {
	f, err := readFields(r, append([]string{"id"}, modifierFields...)...)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.write(w, r, id, access.EditBuild, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		var clientID *uuid.UUID
		if _, err := f.decode("id", &clientID, true); err != nil {
			return change{}, err
		}
		if v, ok, err := addedAs(f); err != nil || (ok && v != "player") {
			return change{}, httpx.Unprocessable("added_as: a DM gives boons and banes through the campaign's gift route")
		}
		if clientID != nil {
			if _, err := q.GetModifier(ctx, db.GetModifierParams{ID: *clientID, CharacterID: id}); err == nil {
				return change{}, nil // already created
			}
		}
		v, err := readModifier(f, modifierValues{active: true, addedAs: "player"}, true)
		if err != nil {
			return change{}, err
		}
		saved, err := q.InsertModifier(ctx, db.InsertModifierParams{ID: clientID, CharacterID: id, Label: v.label, Note: v.note,
			Target: v.target, Op: v.op, Value: v.value, FromLevel: v.fromLevel, Active: v.active, AddedAs: v.addedAs, UserID: &userID})
		if err != nil {
			return change{}, err
		}
		return change{action: "modifier.add", entity: "character_modifier", entityID: &saved.ID, after: toModifier(saved)}, nil
	})
}

// UpdateCharacterModifier is PATCH /characters/{entity_id}/modifiers/{modifier_id} (switch a curse
// off with {"active": false}). A DM's gift is its campaign's DMs' to change, not the player's.
func (h *CharacterRoutes) UpdateCharacterModifier(w http.ResponseWriter, r *http.Request, id api.EntityId, modifierID api.ModifierId, _ api.UpdateCharacterModifierParams) {
	f, err := readFields(r, modifierFields...)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.write(w, r, id, access.ChangeInventory, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		existing, err := q.GetModifier(ctx, db.GetModifierParams{ID: modifierID, CharacterID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return change{}, httpx.NotFound("Modifier %s not found on this character", modifierID)
		}
		if err != nil {
			return change{}, err
		}
		if err := mayChangeModifier(caller(ctx), existing); err != nil {
			return change{}, err
		}
		if v, ok, err := addedAs(f); err != nil || (ok && v != existing.AddedAs) {
			return change{}, httpx.Unprocessable("added_as: it stays %s", existing.AddedAs)
		}
		v, err := readModifier(f, modifierValues{label: existing.Label, note: existing.Note, target: existing.Target, op: existing.Op,
			value: existing.Value, fromLevel: existing.FromLevel, active: existing.Active, addedAs: existing.AddedAs}, false)
		if err != nil {
			return change{}, err
		}
		saved, err := q.UpdateModifier(ctx, db.UpdateModifierParams{ID: modifierID, CharacterID: id, Label: v.label, Note: v.note,
			Target: v.target, Op: v.op, Value: v.value, FromLevel: v.fromLevel, Active: v.active, AddedAs: v.addedAs, UserID: &userID})
		if err != nil {
			return change{}, err
		}
		return change{action: "modifier.update", entity: "character_modifier", entityID: &saved.ID, before: toModifier(existing), after: toModifier(saved)}, nil
	})
}

// DeleteCharacterModifier is DELETE /characters/{entity_id}/modifiers/{modifier_id}. A DM's gift is
// its campaign's DMs' to remove.
func (h *CharacterRoutes) DeleteCharacterModifier(w http.ResponseWriter, r *http.Request, id api.EntityId, modifierID api.ModifierId, _ api.DeleteCharacterModifierParams) {
	h.write(w, r, id, access.ChangeInventory, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		existing, err := q.GetModifier(ctx, db.GetModifierParams{ID: modifierID, CharacterID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return change{}, httpx.NotFound("Modifier %s not found on this character", modifierID)
		}
		if err != nil {
			return change{}, err
		}
		if err := mayChangeModifier(caller(ctx), existing); err != nil {
			return change{}, err
		}
		if err := q.DeleteModifier(ctx, db.DeleteModifierParams{ID: modifierID, CharacterID: id}); err != nil {
			return change{}, err
		}
		return change{action: "modifier.remove", entity: "character_modifier", entityID: &existing.ID, before: toModifier(existing)}, nil
	})
}
