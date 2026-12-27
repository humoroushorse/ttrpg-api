package tabletop

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// The DM's curtain (docs/vtt/lld-dnd.md, "DM curtain"): players behind it see no scene and are sent none of
// its events, only their own characters, while the DM switches scenes or sets one up. It's campaign-wide,
// with the players it's lifted for as exceptions, so a player who joins while it's down is behind it too.

// CurtainChanged: the curtain went down or up, or was lifted for someone. DMs get it whole; a player whose
// side of it changed is sent `reload`, and the rest nothing, so lifting it for one tells nobody else.
const CurtainChanged = "curtain.changed"

// CurtainView is the curtain as DMs see it (VttCurtain), and curtain.changed's payload.
type CurtainView struct {
	Down          bool        `json:"down"`
	LiftedUserIDs []uuid.UUID `json:"lifted_user_ids"`
}

// Curtained reports whether the viewer is behind the curtain. DMs never are, nor is a player view.
func (v *Viewer) Curtained() bool { return v.Pinned == nil && v.behindCurtain() }

// behindCurtain: the curtain is down for this player, a player view's too (which shows the scene anyway).
func (v *Viewer) behindCurtain() bool { return !v.DM() && v.Curtain && !v.Lifted }

// applyCurtain is curtain.changed for v: true when v's side of it changed.
func (v *Viewer) applyCurtain(e Event) bool {
	var p CurtainView
	_ = json.Unmarshal(e.Payload, &p)
	was := v.Curtained()
	v.Curtain, v.Lifted = p.Down, slices.Contains(p.LiftedUserIDs, v.UserID)
	return v.Curtained() != was
}

// passesCurtain reports what a player behind the curtain is still sent: their own characters' hit points and
// statuses, and the table's settings. Everything of a scene stays behind it.
func (v *Viewer) passesCurtain(e Event) bool {
	switch e.Type {
	case TableUpdated, PlayUpdated, ClockChanged:
		return true
	case CharacterUpdated:
		var p characterUpdatedPayload
		return json.Unmarshal(e.Payload, &p) == nil && v.Editable[p.CharacterID]
	case SpellStarted, SpellUpdated, SpellEnded, SpellCastInstant:
		return v.spellEvent(e)
	case ItemsChanged, ItemsRecharged:
		var p itemsChangedPayload
		return json.Unmarshal(e.Payload, &p) == nil && v.Editable[p.CharacterID]
	}
	return false
}

// curtainedAccessChanged: behind the curtain a player sees only their own characters, so one shared with them or
// taken away (character.access_changed) reloads their tab, which comes back still curtained, with the new list.
// Anything else behind the curtain does nothing.
func (v *Viewer) curtainedAccessChanged(e Event, editableBefore map[uuid.UUID]bool) StreamAction {
	if e.Type != CharacterAccessChanged || editableBefore == nil {
		return Continue
	}
	var p accessPayload
	if json.Unmarshal(e.Payload, &p) != nil || editableBefore[p.CharacterID] == v.Editable[p.CharacterID] {
		return Continue
	}
	return ReloadForCurtain
}

// ownCharacters are the campaign's characters the viewer may change: what a curtained player's tab shows.
func (v *Viewer) ownCharacters() []uuid.UUID {
	out := []uuid.UUID{}
	for id := range v.Known {
		if v.Editable[id] {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return out
}

// characterCommand: a change to a character (hit points, statuses, concentration, slots, its spells, a rest), the
// one kind of command a player behind the curtain may still send. Whether it's theirs to change is the command's own
// check. One putting something on the map (a token, a cast's area) needs a scene.
func characterCommand(typ string, f fields) bool {
	if f.has("token_id") || f.has("area") {
		return false
	}
	switch typ {
	case HealthUpdate, HealthUndo, HealthRevive, EffectAdd, EffectRemove, ConcentrationDrop, SlotsUpdate, UseSet,
		SpellCast, SaveRoll:
		return f.has("character_id")
	case SpellCancel, SpellEnd:
		return f.has("active_spell_id")
	case Rest:
		return f.has("character_ids")
	case ItemRechargeRoll:
		return f.has("character_id")
	case DiceRoll, SheetRoll, ClockSet, ClockNext, ItemUndo:
		// not a character's, but no scene's either
		return true
	}
	return false
}

// commandScene is the scene a command is made on: the one named, or the caller's. A change to a character names none
// and needs none: with no scene up (behind the curtain, or before the first scene) it's made with no scene, only the
// campaign. A fight command may name a scene the caller isn't on when they play in its fight.
func commandScene(ctx context.Context, q *db.Queries, who access.Campaign, st db.LockTableStateRow, campaignID,
	userID uuid.UUID, typ string, f fields, sceneID uuid.UUID, sceneGiven bool) (db.DndVttScene, error) {
	onScene := sceneID
	if !sceneGiven {
		at := current(st)
		if at == nil && characterCommand(typ, f) {
			return db.DndVttScene{CampaignID: campaignID}, nil
		}
		if at == nil {
			return db.DndVttScene{}, httpx.Unprocessable("scene_id: field required (no scene is up)")
		}
		onScene = *at
	}
	if err := who.RequireScene(onScene, current(st)); err != nil {
		if !slices.Contains(fightCommands, typ) {
			return db.DndVttScene{}, err
		}
		if plays, playsErr := playsFightOn(ctx, q, who, userID, onScene); playsErr != nil || !plays {
			return db.DndVttScene{}, firstErr(playsErr, err)
		}
	}
	return liveScene(ctx, q, campaignID, onScene)
}

// SetVttCurtain is PUT /vtt/campaigns/{entity_id}/curtain (DMs): down for every player but those it's lifted
// for, or up for everyone. Each request is the whole curtain, so sending the same one again changes nothing.
func (h *TableRoutes) SetVttCurtain(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	in, err := readCurtain(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var out seqResult
	err = h.write(ctx, id, access.ManageScenes, func(q *db.Queries, _ access.Campaign, st db.LockTableStateRow, userID uuid.UUID) ([]Event, error) {
		for _, member := range in.LiftedUserIDs {
			row, err := q.CampaignAccess(ctx, db.CampaignAccessParams{UserID: member, CampaignID: id})
			if err != nil {
				return nil, err
			}
			switch access.CampaignFrom(id, member, row.OwnerID, row.Role, row.Settings).Role {
			case access.None:
				return nil, httpx.Unprocessable("lifted_user_ids: %s isn't in this campaign", member)
			case access.DM:
				return nil, httpx.Unprocessable("lifted_user_ids: DMs never see the curtain; this lifts it for players")
			}
		}
		lifted, err := q.CurtainLifted(ctx, id)
		if err != nil {
			return nil, err
		}
		if st.Curtain == in.Down && slices.Equal(lifted, in.LiftedUserIDs) {
			return nil, nil
		}
		if err := q.ClearCurtainLifted(ctx, db.ClearCurtainLiftedParams{By: userID, CampaignID: id, KeepUserIds: in.LiftedUserIDs}); err != nil {
			return nil, err
		}
		if len(in.LiftedUserIDs) > 0 {
			if err := q.LiftCurtainFor(ctx, db.LiftCurtainForParams{CampaignID: id, UserIds: in.LiftedUserIDs, By: userID}); err != nil {
				return nil, err
			}
		}
		e, err := appendEvent(ctx, q, id, userID, nil, draft{typ: CurtainChanged, audience: AudienceAll, payload: in})
		if err != nil {
			return nil, err
		}
		if err := q.SetCurtain(ctx, db.SetCurtainParams{Curtain: in.Down, Seq: e.Seq, By: userID, CampaignID: id}); err != nil {
			return nil, err
		}
		out.Seq = &e.Seq
		return []Event{e}, nil
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// readCurtain reads {down, lifted_user_ids}: each player once, in id order, so the same curtain compares equal.
func readCurtain(r *http.Request) (CurtainView, error) {
	in := CurtainView{LiftedUserIDs: []uuid.UUID{}}
	f, err := readFields(r, "down", "lifted_user_ids")
	if err != nil {
		return in, err
	}
	if present, err := f.decode("down", &in.Down, false); err != nil || !present {
		return in, firstErr(err, httpx.Unprocessable("down: field required"))
	}
	var lifted []uuid.UUID
	if _, err := f.decode("lifted_user_ids", &lifted, true); err != nil {
		return in, err
	}
	if !in.Down && len(lifted) > 0 {
		return in, httpx.Unprocessable("lifted_user_ids: only while the curtain is down")
	}
	if len(lifted) > 200 {
		return in, httpx.Unprocessable("lifted_user_ids: at most 200")
	}
	slices.SortFunc(lifted, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	in.LiftedUserIDs = append(in.LiftedUserIDs, slices.Compact(lifted)...)
	return in, nil
}
