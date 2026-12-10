package tabletop

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// A fight on another scene (docs/vtt/lld-dnd.md, "Away tokens"): fights are a scene's, and players get only their
// scene's events, so one down the stairwell would lose track of a fight their character is in. A player keeps
// getting the encounter events of every fight they play a combatant in, wherever they are; their state has those
// fights as fights_elsewhere, and they may roll, mark a reaction and end their turn in them.

// fightCommands are what a player may send on a fight elsewhere.
var fightCommands = []string{InitiativeRoll, CombatantUpdate, TurnNext}

func isEncounterEvent(typ string) bool {
	return typ == EncounterStarted || typ == EncounterUpdated || typ == EncounterTurned || typ == EncounterEnded
}

// playerLook is a combatant's token as players see it, for a player following the fight from another scene.
func playerLook(tok TokenRecord) *CombatantLook {
	view, ok := (&Viewer{Campaign: access.Campaign{Role: access.Player}}).Token(tok)
	if !ok {
		return nil
	}
	return &CombatantLook{Kind: tok.Kind, CharacterID: tok.CharacterID, Name: view.Name, Number: view.Number,
		Disposition: view.Disposition, ImageURL: view.ImageURL}
}

// loadFights: the fights the viewer plays a combatant in, on any scene (players; DMs see every scene's).
func (v *Viewer) loadFights(ctx context.Context, q *db.Queries, campaignID uuid.UUID) error {
	v.fights = map[uuid.UUID]map[uuid.UUID]bool{}
	if v.DM() {
		return nil
	}
	rows, err := q.PlayerFights(ctx, db.PlayerFightsParams{CampaignID: campaignID, CharacterIds: v.ownCharacters()})
	if err != nil {
		return err
	}
	v.fightScenes = map[uuid.UUID]uuid.UUID{}
	for _, row := range rows {
		if v.fights[row.EncounterID] == nil {
			v.fights[row.EncounterID] = map[uuid.UUID]bool{}
		}
		v.fights[row.EncounterID][row.CombatantID] = true
		v.fightScenes[row.EncounterID] = row.SceneID
	}
	return nil
}

// inFight: the viewer plays a combatant in the encounter.
func (v *Viewer) inFight(encounterID uuid.UUID) bool { return len(v.fights[encounterID]) > 0 }

// fightScenesElsewhere: the scenes, other than the viewer's, of fights they're in.
func (v *Viewer) fightScenesElsewhere() []uuid.UUID {
	current := v.Current()
	var out []uuid.UUID
	for id, scene := range v.fightScenes {
		if v.inFight(id) && (current == nil || scene != *current) && !slices.Contains(out, scene) {
			out = append(out, scene)
		}
	}
	return out
}

// encounterIDOf reads an encounter event's encounter.
func encounterIDOf(e Event) (uuid.UUID, bool) {
	var p struct {
		EncounterID uuid.UUID `json:"encounter_id"`
		Encounter   struct {
			ID uuid.UUID `json:"id"`
		} `json:"encounter"`
	}
	if json.Unmarshal(e.Payload, &p) != nil {
		return uuid.Nil, false
	}
	if p.EncounterID == uuid.Nil {
		p.EncounterID = p.Encounter.ID
	}
	return p.EncounterID, p.EncounterID != uuid.Nil
}

// followsFight keeps track of the fights v plays a combatant in, and reports whether e is one of theirs (before
// or after it: an ended fight was theirs, a started one is).
func (v *Viewer) followsFight(e Event) bool {
	if v.DM() || e.SceneID == nil {
		return false
	}
	id, ok := encounterIDOf(e)
	if !ok {
		return false
	}
	was := v.inFight(id)
	plays := func(r CombatantRecord) bool {
		return v.Campaign.CanMoveToken(access.Token{ID: r.TokenID, Layer: r.Layer, CharacterID: r.CharacterID,
			ControllerCharacterID: r.ControllerCharacterID, SeenBy: r.SeenBy}, v.Editable)
	}
	if v.fights == nil {
		v.fights = map[uuid.UUID]map[uuid.UUID]bool{}
	}
	if v.fightScenes == nil {
		v.fightScenes = map[uuid.UUID]uuid.UUID{}
	}
	mine := v.fights[id]
	if mine == nil {
		mine = map[uuid.UUID]bool{}
	}
	switch e.Type {
	case EncounterStarted:
		var p encounterStartedPayload
		_ = json.Unmarshal(e.Payload, &p)
		for _, r := range p.Combatants {
			if plays(r) {
				mine[r.ID] = true
			}
		}
	case EncounterUpdated:
		var p encounterUpdatedPayload
		_ = json.Unmarshal(e.Payload, &p)
		for _, r := range p.Combatants {
			if plays(r) {
				mine[r.ID] = true
			}
		}
		for _, removed := range p.Removed {
			delete(mine, removed)
		}
	case EncounterEnded:
		delete(v.fights, id)
		delete(v.fightScenes, id)
		return was
	}
	v.fights[id], v.fightScenes[id] = mine, *e.SceneID
	return was || len(mine) > 0
}

// playsFightOn: the caller plays a combatant in the fight on sceneID, though they're on another scene.
func playsFightOn(ctx context.Context, q *db.Queries, who access.Campaign, userID, sceneID uuid.UUID) (bool, error) {
	characters, err := q.CampaignCharacterEditors(ctx, db.CampaignCharacterEditorsParams{CampaignID: who.ID, UserID: userID})
	if err != nil {
		return false, err
	}
	v := NewViewer(userID, who, nil, nil, characters)
	if err := v.loadFights(ctx, q, who.ID); err != nil {
		return false, err
	}
	for id, scene := range v.fightScenes {
		if scene == sceneID && v.inFight(id) {
			return true, nil
		}
	}
	return false, nil
}
