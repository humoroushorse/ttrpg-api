package tabletop

import (
	"encoding/json"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// A player sees the combatants they have seen (KnownCombatants, or visible now), a hidden one as last
// seen. Initiative numbers are for characters: a marker's would give away its Dexterity.

type EncounterView struct {
	ID      uuid.UUID `json:"id"`
	SceneID uuid.UUID `json:"scene_id"`
	Round   int32     `json:"round"`
	// null for a player who doesn't know that combatant, too
	TurnCombatantID *uuid.UUID `json:"turn_combatant_id"`
	// sent back as from
	TurnSeq *int64 `json:"turn_seq"`
	// in order
	Combatants []CombatantView `json:"combatants"`
}

type CombatantView struct {
	ID      uuid.UUID `json:"id"`
	TokenID uuid.UUID `json:"token_id"`
	// a marker's only for the DMs and whoever plays it
	Initiative *int32 `json:"initiative"`
	Rolled     bool   `json:"rolled"`
	// the DMs and whoever plays it
	Roll *int32 `json:"roll,omitempty"`
	// both d20s, on the event that rolled them with advantage or disadvantage
	Dice            []int32 `json:"dice,omitempty"`
	InitiativeBonus *int32  `json:"initiative_bonus,omitempty"`
	ReactionUsed    bool    `json:"reaction_used"`
	TurnUse
	// a player's look of one they knew stays as it was while hidden
	Hidden bool           `json:"hidden"`
	Look   *CombatantLook `json:"look,omitempty"`
	CanAct bool           `json:"can_act"`
	// in the tracker's Away section, out of the order (the DM's call; everyone sees it)
	MovedAway bool `json:"moved_away"`
	// players: its token as they see it, for a fight followed from another scene (Look is a hidden one's); DMs too
	// while it's elsewhere, as the fight's scene doesn't have it
	Face *CombatantLook `json:"face,omitempty"`
	// its token went to another scene through a link: the fight spans both
	Elsewhere bool `json:"elsewhere,omitempty"`
	// DMs: that scene
	TokenSceneID *uuid.UUID `json:"token_scene_id,omitempty"`
}

func (v *Viewer) know(id uuid.UUID) {
	if v.KnownCombatants == nil {
		v.KnownCombatants = map[uuid.UUID]bool{}
	}
	v.KnownCombatants[id] = true
}

func (v *Viewer) knows(id uuid.UUID) bool { return v.DM() || v.KnownCombatants[id] }

// Combatant: a player seeing it knows it from here on. fightScene: the fight's, to tell a token elsewhere.
func (v *Viewer) Combatant(r CombatantRecord, fightScene uuid.UUID) (CombatantView, bool) {
	tok := access.Token{ID: r.TokenID, Layer: r.Layer, CharacterID: r.CharacterID, ControllerCharacterID: r.ControllerCharacterID,
		SeenBy: r.SeenBy}
	if !v.Campaign.TokenVisible(tok, v.Editable) {
		h := r.Hidden
		if !v.KnownCombatants[r.ID] || h == nil {
			return CombatantView{}, false
		}
		look := h.Look
		return CombatantView{ID: r.ID, TokenID: r.TokenID, Initiative: h.Initiative, Rolled: h.Rolled,
			ReactionUsed: h.ReactionUsed, Hidden: true, Look: &look}, true
	}
	plays := v.Campaign.CanMoveToken(tok, v.Editable)
	out := CombatantView{ID: r.ID, TokenID: r.TokenID, Rolled: r.Initiative != nil, ReactionUsed: r.ReactionUsed,
		TurnUse: r.TurnUse, Hidden: tok.HiddenFromPlayers(), CanAct: plays, MovedAway: r.MovedAway}
	if plays || r.Kind == "character" {
		out.Initiative = r.Initiative
	}
	if plays {
		bonus := r.InitiativeBonus
		out.Roll, out.Dice, out.InitiativeBonus = r.Roll, r.Dice, &bonus
	}
	// a record from before fights spanned scenes has no token scene
	out.Elsewhere = r.TokenSceneID != uuid.Nil && r.TokenSceneID != fightScene
	if !v.DM() {
		v.know(r.ID)
		out.Face = r.Face
	} else if out.Elsewhere {
		scene := r.TokenSceneID
		out.Face, out.TokenSceneID = r.Face, &scene
	}
	return out, true
}

// Encounter adds to KnownCombatants, so a state with fights on other scenes builds each in turn.
func (v *Viewer) Encounter(enc db.DndVttEncounter, rows []db.CombatantsRow, tokens map[uuid.UUID]TokenRecord) *EncounterView {
	if v.KnownCombatants == nil {
		v.KnownCombatants = map[uuid.UUID]bool{}
	}
	for _, r := range rows {
		if r.Known {
			v.KnownCombatants[r.ID] = true
		}
	}
	out := &EncounterView{ID: enc.ID, SceneID: enc.SceneID, Round: enc.Round, TurnSeq: enc.TurnSeq, Combatants: []CombatantView{}}
	for _, r := range rows {
		tok, ok := tokens[r.TokenID]
		if !ok {
			continue // a soft-deleted character's
		}
		if view, ok := v.Combatant(combatantRecord(combatantFromRow(r), tok), enc.SceneID); ok {
			out.Combatants = append(out.Combatants, view)
		}
	}
	if id := enc.TurnCombatantID; id != nil && v.knows(*id) {
		out.TurnCombatantID = id
	}
	return out
}

type (
	encounterUpdatedView struct {
		EncounterID uuid.UUID       `json:"encounter_id"`
		Combatants  []CombatantView `json:"combatants"`
		Removed     []uuid.UUID     `json:"removed"`
		// absent when the order didn't change
		Order []uuid.UUID `json:"order,omitempty"`
	}
	encounterTurnedView struct {
		EncounterID      uuid.UUID           `json:"encounter_id"`
		Round            int32               `json:"round"`
		TurnCombatantID  *uuid.UUID          `json:"turn_combatant_id"`
		TurnSeq          int64               `json:"turn_seq"`
		Back             bool                `json:"back"`
		ReactionCleared  *uuid.UUID          `json:"reaction_cleared,omitempty"`
		ReactionRestored *uuid.UUID          `json:"reaction_restored,omitempty"`
		Ended            []endedEffectNotice `json:"ended"`
	}
	endedEffectNotice struct {
		CharacterID *uuid.UUID `json:"character_id,omitempty"`
		TokenID     *uuid.UUID `json:"token_id,omitempty"`
		EffectID    uuid.UUID  `json:"effect_id"`
		Name        string     `json:"name"`
	}
	encounterEndedView struct {
		EncounterID uuid.UUID `json:"encounter_id"`
		Rounds      int32     `json:"rounds"`
	}
)

// encounterEvent: the stream has checked the scene already.
func (v *Viewer) encounterEvent(e Event) (any, bool) {
	switch e.Type {
	case EncounterStarted:
		var p encounterStartedPayload
		if json.Unmarshal(e.Payload, &p) != nil {
			return nil, false
		}
		seq := e.Seq
		view := EncounterView{ID: p.Encounter.ID, SceneID: p.Encounter.SceneID, Round: p.Encounter.Round, TurnSeq: &seq,
			Combatants: []CombatantView{}}
		for _, r := range p.Combatants {
			if c, ok := v.Combatant(r, p.Encounter.SceneID); ok {
				view.Combatants = append(view.Combatants, c)
			}
		}
		return map[string]any{"encounter": view}, true
	case EncounterUpdated:
		var p encounterUpdatedPayload
		if json.Unmarshal(e.Payload, &p) != nil {
			return nil, false
		}
		out := encounterUpdatedView{EncounterID: p.EncounterID, Combatants: []CombatantView{}, Removed: []uuid.UUID{}}
		var fightScene uuid.UUID
		if e.SceneID != nil {
			fightScene = *e.SceneID
		}
		for _, r := range p.Combatants {
			if c, ok := v.Combatant(r, fightScene); ok {
				out.Combatants = append(out.Combatants, c)
			}
		}
		for _, id := range p.Removed {
			if v.knows(id) {
				out.Removed = append(out.Removed, id)
				delete(v.KnownCombatants, id)
			}
		}
		if p.Order != nil {
			out.Order = []uuid.UUID{}
			for _, id := range p.Order {
				if v.knows(id) {
					out.Order = append(out.Order, id)
				}
			}
		}
		if len(out.Combatants) == 0 && len(out.Removed) == 0 && out.Order == nil {
			return nil, false
		}
		return out, true
	case EncounterTurned:
		return v.turned(e)
	case EncounterEnded:
		var p encounterEndedPayload
		if json.Unmarshal(e.Payload, &p) != nil {
			return nil, false
		}
		return encounterEndedView{EncounterID: p.EncounterID, Rounds: p.Rounds}, true
	}
	return nil, false
}

func (v *Viewer) turned(e Event) (any, bool) {
	var p turnedPayload
	if json.Unmarshal(e.Payload, &p) != nil {
		return nil, false
	}
	out := encounterTurnedView{EncounterID: p.EncounterID, Round: p.Round, TurnSeq: e.Seq, Back: p.Undid != nil,
		Ended: []endedEffectNotice{}}
	if p.Undid != nil && p.TurnSeq != nil {
		out.TurnSeq = *p.TurnSeq
	}
	known := func(id *uuid.UUID) *uuid.UUID {
		if id != nil && v.knows(*id) {
			return id
		}
		return nil
	}
	out.TurnCombatantID, out.ReactionCleared, out.ReactionRestored = known(p.CombatantID), known(p.ReactionCleared),
		known(p.ReactionRestored)
	for _, ended := range p.Ended {
		var s sight
		if ended.CharacterID != nil {
			s = v.sightOf(ended.CharacterID, nil)
		} else {
			at := access.Token{Layer: ended.Layer, ControllerCharacterID: ended.ControllerCharacterID, SeenBy: ended.SeenBy}
			if !v.Campaign.TokenVisible(at, v.Editable) {
				continue
			}
			s = v.sightOf(nil, ended.ControllerCharacterID)
		}
		fx := ended.Effect
		if fx.Visibility == VisibleAll || (fx.Visibility == VisibleOwner && s.full) || s.dm {
			out.Ended = append(out.Ended, endedEffectNotice{CharacterID: ended.CharacterID, TokenID: ended.TokenID,
				EffectID: fx.ID, Name: fx.Name})
		}
	}
	return out, true
}
