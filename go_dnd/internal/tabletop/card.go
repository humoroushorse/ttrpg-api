package tabletop

import (
	"net/http"

	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/humoroushorse/go_dnd/pkg/logging"
)

// characterCard is what a token's card shows of its character (VttCharacterCard).
type characterCard struct {
	CharacterID uuid.UUID `json:"character_id"`
	Health      Health    `json:"health"`
	// the sheet's numbers, for whoever may see the sheet; null for the rest
	Stats *CharacterStats `json:"stats"`
	// the viewer may change its hit points and conditions
	CanEdit bool `json:"can_edit"`
	// the viewer may open its sheet
	CanViewSheet bool `json:"can_view_sheet"`
	// for whoever may edit it: its active spells, and whether they may cast it a spell without a slot
	ActiveSpells       []ActiveSpellRecord `json:"active_spells,omitempty"`
	CanCastWithoutSlot bool                `json:"can_cast_without_slot,omitempty"`
	// with can_edit: the viewer may bring it back when it's dead (health.revive)
	CanRevive bool `json:"can_revive,omitempty"`
	// who rolls its sheet's dice: the campaign's play.dice, or with no campaign the character's own (app, players)
	Dice string `json:"dice"`
}

// ReadVttCharacter is GET /vtt/campaigns/{entity_id}/characters/{character_id}: a character's card, as
// the caller may see it. The sheet's numbers need its sheet; hit points in numbers need editing it (or
// being a DM). When the sheet's maximum or armor class differs from the one kept for the token's HP bar
// and AC shield (a level up, new armor), they're kept again and everyone gets character.updated; not for a DM
// reading it as a player would (view_as), which writes nothing.
func (h *TableRoutes) ReadVttCharacter(w http.ResponseWriter, r *http.Request, id api.EntityId, characterID api.CharacterId,
	p api.ReadVttCharacterParams) {
	ctx := r.Context()
	out, refresh, err := func() (characterCard, *CharacterStats, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return characterCard{}, nil, err
		}
		q := db.New(h.replica)
		who, err := require(ctx, q, id, userID, access.ViewTable)
		if err != nil {
			return characterCard{}, nil, err
		}
		view, err := viewAs(ctx, q, who, userID, (*string)(p.ViewAs))
		if err != nil {
			return characterCard{}, nil, err
		}
		if view != nil {
			userID, who = view.UserID, view.Campaign
		}
		characters, err := q.CampaignCharacterEditors(ctx, db.CampaignCharacterEditorsParams{CampaignID: id, UserID: userID})
		if err != nil {
			return characterCard{}, nil, err
		}
		viewer := NewViewer(userID, who, nil, nil, characters)
		if !viewer.Known[characterID] {
			return characterCard{}, nil, httpx.NotFound("Character %s not found", characterID)
		}
		play, err := loadPlayState(ctx, q, characterID)
		if err != nil {
			return characterCard{}, nil, err
		}
		s := viewer.sightOf(&characterID, nil)
		full, sheet := s.full, s.sheet
		out := characterCard{CharacterID: characterID, CanEdit: full, CanViewSheet: sheet, Dice: who.Play.Dice}
		var refresh *CharacterStats
		if (sheet || play.Max == nil || play.ArmorClass == nil) && h.table.stats != nil {
			stats, err := h.table.stats(ctx, characterID)
			if err != nil {
				return characterCard{}, nil, err
			}
			if sheet {
				out.Stats = &stats
			}
			m, ac := int32(max(stats.MaxHP, 1)), int32(max(stats.ArmorClass, 0))
			if view == nil && (!sameInt(play.Max, &m) || !sameInt(play.ArmorClass, &ac)) {
				play.Max, play.ArmorClass, refresh = &m, &ac, &stats
			}
		}
		out.Health = play.view(s)
		if full {
			if out.ActiveSpells, err = characterActiveSpells(ctx, q, id, characterID); err != nil {
				return characterCard{}, nil, err
			}
			st, err := tableState(ctx, q, id, userID)
			if err != nil {
				return characterCard{}, nil, err
			}
			settings := parseTableSettings(st.Settings)
			out.CanCastWithoutSlot = viewer.DM() || settings.CastWithoutSlot == CastWithoutSlotPlayers
			// full is the DMs and its players
			out.CanRevive = viewer.DM() || settings.Revive == RevivePlayers
		}
		return out, refresh, nil
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	if refresh != nil {
		// best effort: the card is answered either way, and the next HP change keeps it too
		if err := h.keepSheetNumbers(r, id, characterID, *refresh); err != nil {
			logging.FromContext(ctx).Warn("couldn't keep a character's sheet numbers", "character_id", characterID, "error", err)
		}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// keepSheetNumbers stores the sheet's maximum and armor class for the token's HP bar and AC shield, and
// tells everyone, when they changed.
func (h *TableRoutes) keepSheetNumbers(r *http.Request, campaignID, characterID uuid.UUID, stats CharacterStats) error {
	ctx := r.Context()
	maxHP, ac := int32(max(stats.MaxHP, 1)), int32(max(stats.ArmorClass, 0))
	return h.write(ctx, campaignID, access.ViewTable, func(q *db.Queries, _ access.Campaign, _ db.LockTableStateRow, userID uuid.UUID) ([]Event, error) {
		before, err := loadPlayState(ctx, q, characterID)
		if err != nil || (sameInt(before.Max, &maxHP) && sameInt(before.ArmorClass, &ac)) {
			return nil, err // another request kept them first
		}
		after := before
		after.Max, after.ArmorClass = &maxHP, &ac
		if after.Current != nil && *after.Current >= maxHP {
			after.Current = nil
		}
		if err := saveCharacterPlay(ctx, q, characterID, userID, after); err != nil {
			return nil, err
		}
		// Before, not Previous: the sheet's numbers, not a change made at the table, so there's no undo
		e, err := appendEvent(ctx, q, campaignID, userID, nil, draft{typ: CharacterUpdated, audience: AudienceAll,
			payload: characterUpdatedPayload{CharacterID: characterID, State: after, Before: &before}})
		return []Event{e}, err
	})
}
