package characters

import (
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
)

// SwitchOnCharacterSpell is PUT /characters/{entity_id}/always-on/{spell_id}: one of the character's Always on
// switches on (Guidance on every check, True Strike on every weapon attack), until switched off. The character's
// own, in or out of a campaign; whoever plays it and its DMs. Not a change to its build: no version, no history.
func (h *CharacterRoutes) SwitchOnCharacterSpell(w http.ResponseWriter, r *http.Request, id api.EntityId,
	spellID api.SpellId) {
	h.switchAlwaysOn(w, r, id, spellID, true)
}

// SwitchOffCharacterSpell is DELETE /characters/{entity_id}/always-on/{spell_id}.
func (h *CharacterRoutes) SwitchOffCharacterSpell(w http.ResponseWriter, r *http.Request, id api.EntityId,
	spellID api.SpellId) {
	h.switchAlwaysOn(w, r, id, spellID, false)
}

func (h *CharacterRoutes) switchAlwaysOn(w http.ResponseWriter, r *http.Request, id, spellID uuid.UUID, on bool) {
	ctx := r.Context()
	var userID uuid.UUID
	var campaignID *uuid.UUID
	err := func() error {
		var err error
		userID, err = h.users.CurrentUserID(ctx)
		if err != nil {
			return err
		}
		q := db.New(h.master)
		who, err := requireCharacter(ctx, q, id, userID, access.SwitchAlwaysOn)
		if err != nil {
			return err
		}
		campaignID = who.CampaignID
		if !on {
			_, err := q.RemoveAlwaysOn(ctx, db.RemoveAlwaysOnParams{CharacterID: id, SpellID: spellID})
			return err
		}
		switches, err := h.alwaysOnSwitches(ctx, q, id)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(switches, func(s alwaysOnSwitch) bool { return s.SpellID == spellID }) {
			return httpx.Unprocessable("spell_id: not a cantrip of the character's that Always on is for")
		}
		_, err = q.AddAlwaysOn(ctx, db.AddAlwaysOnParams{CharacterID: id, SpellID: spellID, UserID: userID})
		return err
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// its sheet open elsewhere (another tab, the DM's) reads its roll situation again
	if campaignID != nil {
		h.feed.Publish(ctx, campaignfeed.Event{Type: campaignfeed.CharacterChanged, CampaignID: *campaignID,
			CharacterIDs: []uuid.UUID{id}, By: userID, At: time.Now().UTC()})
	}
	w.WriteHeader(http.StatusNoContent)
}
