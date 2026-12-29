package tabletop

import (
	"encoding/json"
	"math/rand/v2"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Encounters (docs/vtt/lld-dnd.md, "Encounters"). A turn command names the turn it saw (from:
// turn_seq), so of two clicks at once the second is refused instead of skipping a turn.

const (
	EncounterStart  = "encounter.start"
	EncounterEnd    = "encounter.end"
	CombatantAdd    = "combatant.add"
	CombatantRemove = "combatant.remove"
	InitiativeRoll  = "initiative.roll"
	InitiativeSort  = "initiative.sort"
	CombatantUpdate = "combatant.update"
	TurnNext        = "turn.next"
	TurnPrevious    = "turn.previous"
)

// All are the fight's scene's: players get them only while on it.
const (
	EncounterStarted = "encounter.started"
	EncounterUpdated = "encounter.updated"
	EncounterTurned  = "encounter.turned"
	EncounterEnded   = "encounter.ended"
	// live and DMs only: a prompt, not state, so dismissing it changes nothing
	CombatantDown = "combatant.down"
)

var encounterCommandFields = map[string][]string{
	EncounterStart:  {"token_ids", "roll_markers"},
	EncounterEnd:    {},
	CombatantAdd:    {"token_id", "roll", "mode", "initiative_bonus"},
	CombatantRemove: {"combatant_id"},
	InitiativeRoll:  {"combatant_ids", "mode", "entered"},
	InitiativeSort:  {},
	CombatantUpdate: {"combatant_id", "initiative", "initiative_bonus", "reaction_used", "before_combatant_id", "moved_away",
		"action_used", "bonus_action_used", "movement_used", "movement_extra"},
	TurnNext:     {"from"},
	TurnPrevious: {"from"},
}

const maxCombatants = 100

// swapped in tests
var (
	rollD20  = func() int32 { return rand.Int32N(20) + 1 }
	tiebreak = func(n int) int { return rand.IntN(n) }
)

// CombatantRecord carries the token's facts too: each viewer's copy is built from them.
type CombatantRecord struct {
	ID              uuid.UUID `json:"id"`
	TokenID         uuid.UUID `json:"token_id"`
	Initiative      *int32    `json:"initiative"`
	InitiativeBonus int32     `json:"initiative_bonus"`
	Roll            *int32    `json:"roll"`
	// both d20s, on the event that rolled them with advantage or disadvantage (only the kept one is saved)
	Dice         []int32 `json:"dice,omitempty"`
	ReactionUsed bool    `json:"reaction_used"`
	TurnUse
	Layer                 string     `json:"layer"`
	SeenBy                string     `json:"seen_by,omitempty"`
	Kind                  string     `json:"kind"`
	CharacterID           *uuid.UUID `json:"character_id"`
	ControllerCharacterID *uuid.UUID `json:"controller_character_id"`
	// on the DM layer: what players last saw
	Hidden *CombatantSnapshot `json:"hidden,omitempty"`
	// the DM moved it to Away: out of the order until it's back
	MovedAway bool `json:"moved_away,omitempty"`
	// its token as players see it, for those following the fight from another scene
	Face *CombatantLook `json:"face,omitempty"`
	// the scene its token is on: another than the fight's once it went through a link (a fight across scenes)
	TokenSceneID uuid.UUID `json:"token_scene_id"`
}

// CombatantSnapshot is the same for every player; hit points stay out of it.
type CombatantSnapshot struct {
	Look CombatantLook `json:"look"`
	// a character's; players never see a marker's
	Initiative *int32 `json:"initiative"`
	// players see that a marker rolled, not its number
	Rolled       bool `json:"rolled"`
	ReactionUsed bool `json:"reaction_used"`
}

type CombatantLook struct {
	Kind        string     `json:"kind"`
	CharacterID *uuid.UUID `json:"character_id"`
	Name        string     `json:"name"`
	Number      *int32     `json:"number"`
	Disposition string     `json:"disposition"`
	ImageURL    *string    `json:"image_url"`
}

type EncounterRecord struct {
	ID              uuid.UUID  `json:"id"`
	SceneID         uuid.UUID  `json:"scene_id"`
	Round           int32      `json:"round"`
	TurnCombatantID *uuid.UUID `json:"turn_combatant_id"`
	TurnSeq         *int64     `json:"turn_seq"`
}

type (
	// the combatants in order
	encounterStartedPayload struct {
		Encounter  EncounterRecord   `json:"encounter"`
		Combatants []CombatantRecord `json:"combatants"`
	}
	encounterUpdatedPayload struct {
		EncounterID uuid.UUID         `json:"encounter_id"`
		Combatants  []CombatantRecord `json:"combatants,omitempty"`
		Removed     []uuid.UUID       `json:"removed,omitempty"`
		// when it changed
		Order []uuid.UUID `json:"order,omitempty"`
	}
	turnedPayload struct {
		EncounterID uuid.UUID  `json:"encounter_id"`
		Round       int32      `json:"round"`
		CombatantID *uuid.UUID `json:"combatant_id"`
		Sort        int32      `json:"sort"`
		// so turn.previous can go back
		From turnFrom `json:"from"`
		// what the turn cleared and ended; the effects' states before are in the events just before this one
		ReactionCleared *uuid.UUID `json:"reaction_cleared,omitempty"`
		// the turn's actions and movement its start cleared, as they were (turn.previous puts them back)
		TurnCleared      *turnCleared  `json:"turn_cleared,omitempty"`
		ReactionRestored *uuid.UUID    `json:"reaction_restored,omitempty"`
		Ended            []endedEffect `json:"ended,omitempty"`
		Spells           []endedSpell  `json:"spells,omitempty"`
		// on turn.previous
		Undid   *int64 `json:"undid,omitempty"`
		TurnSeq *int64 `json:"turn_seq,omitempty"`
	}
	turnFrom struct {
		Round       int32      `json:"round"`
		CombatantID *uuid.UUID `json:"combatant_id"`
		Sort        int32      `json:"sort"`
		Seq         *int64     `json:"seq"`
	}
	// Layer and the controller decide who's told
	endedEffect struct {
		CharacterID           *uuid.UUID `json:"character_id,omitempty"`
		TokenID               *uuid.UUID `json:"token_id,omitempty"`
		Layer                 string     `json:"layer,omitempty"`
		SeenBy                string     `json:"seen_by,omitempty"`
		ControllerCharacterID *uuid.UUID `json:"controller_character_id,omitempty"`
		Effect                Effect     `json:"effect"`
	}
	// an active spell a turn ended, as it was
	endedSpell struct {
		ID              uuid.UUID       `json:"id"`
		CharacterID     uuid.UUID       `json:"character_id"`
		SpellID         *uuid.UUID      `json:"spell_id,omitempty"`
		SpellName       string          `json:"spell_name"`
		Level           int16           `json:"level"`
		Slot            string          `json:"slot"`
		Concentration   bool            `json:"concentration,omitempty"`
		Placement       string          `json:"placement"`
		Duration        json.RawMessage `json:"duration,omitempty"`
		CastSceneID     *uuid.UUID      `json:"cast_scene_id,omitempty"`
		CastRound       *int32          `json:"cast_round,omitempty"`
		CastCombatantID *uuid.UUID      `json:"cast_combatant_id,omitempty"`
		RoundsLeft      *int32          `json:"rounds_left,omitempty"`
		Deadline        json.RawMessage `json:"deadline,omitempty"`
	}
	encounterEndedPayload struct {
		EncounterID uuid.UUID   `json:"encounter_id"`
		Rounds      int32       `json:"rounds"`
		TokenIDs    []uuid.UUID `json:"token_ids"`
	}
	combatantDownPayload struct {
		CombatantID uuid.UUID `json:"combatant_id"`
		TokenID     uuid.UUID `json:"token_id"`
	}
)

func combatantRecord(cb db.DndVttCombatant, tok TokenRecord) CombatantRecord {
	out := CombatantRecord{ID: cb.ID, TokenID: cb.TokenID, Initiative: cb.Initiative, InitiativeBonus: cb.InitiativeBonus,
		Roll: cb.Roll, ReactionUsed: cb.ReactionUsed, TurnUse: turnUseOf(cb), Layer: tok.Layer, SeenBy: tok.SeenBy, Kind: tok.Kind, CharacterID: tok.CharacterID,
		ControllerCharacterID: tok.ControllerCharacterID, MovedAway: cb.MovedAway, Face: playerLook(tok),
		TokenSceneID: tok.SceneID}
	if len(cb.HiddenSnapshot) > 0 {
		var snap CombatantSnapshot
		if json.Unmarshal(cb.HiddenSnapshot, &snap) == nil {
			out.Hidden = &snap
		}
	}
	return out
}

// combatantSnapshot takes the token as it was before it went to the DM layer.
func combatantSnapshot(cb db.DndVttCombatant, before TokenRecord, table TableSettings) CombatantSnapshot {
	before.Layer, before.SeenBy = access.LayerTokens, access.SeenByEveryone
	player := &Viewer{Campaign: access.Campaign{Role: access.Player}, Table: table}
	view, _ := player.Token(before)
	snap := CombatantSnapshot{ReactionUsed: cb.ReactionUsed, Rolled: cb.Initiative != nil, Look: CombatantLook{Kind: before.Kind,
		CharacterID: before.CharacterID, Name: view.Name, Number: view.Number, Disposition: view.Disposition,
		ImageURL: view.ImageURL}}
	if before.Kind == "character" {
		snap.Initiative = cb.Initiative
	}
	return snap
}
