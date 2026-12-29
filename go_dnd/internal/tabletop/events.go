// Package tabletop serves /api/v1/vtt: scenes, tokens, commands and the campaign's live event stream
// (docs/vtt). Every saved change is an event in dnd_vtt.event, numbered per campaign; commands append
// it in the same transaction as the rows it changes, and the pod publishes it after commit. Each viewer
// gets their own copy (view.go), so nothing a player may not see reaches their browser.
package tabletop

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Event types.
const (
	SceneCreated   = "scene.created"
	SceneUpdated   = "scene.updated"
	SceneTrashed   = "scene.trashed"
	SceneActivated = "scene.activated"
	MemberMoved    = "member.moved"
	MemberUpdated  = "member.updated"
	MemberLeft     = "member.left"
	TokenAdded     = "token.added"
	TokenUpdated   = "token.updated"
	TokenMoved     = "token.moved"
	TokenRemoved   = "token.removed"
	// a token went through a scene link: on the scene it left and the one it reached
	TokenWent       = "token.went"
	CampaignDeleted = "campaign.deleted"
	// who may edit a character changed (an editor added or removed, a new owner). Never sent as is:
	// each player's stream reloads its can_move facts and sends token.can_move for that character's
	// tokens on their scene
	CharacterAccessChanged = "character.access_changed"
	// sent to a player when tokens they see became movable or stopped being movable
	TokenCanMove = "token.can_move"
	// a character's hit points or conditions changed: everyone, each viewer's copy built for them
	CharacterUpdated = "character.updated"
	// the table's settings changed (how characters arrive, summons): everyone, so their tools follow
	TableUpdated = "table.updated"
	// scenes came back from the trash (DMs only; scene_ids in the payload, the restored one as scene_id)
	SceneRestored = "scene.restored"
	// a scene's start layout was saved (DMs only)
	SceneStartSaved = "scene.start_saved"
	// a scene was put back to its start layout: everyone on it loads it again
	SceneReset = "scene.reset"
	// live, never saved
	Ping = "ping"
	// sent by the stream, not saved: load the state again and reconnect from its seq
	Reload = "reload"
)

// Who a saved event is for, before the per-viewer rules in view.go.
const (
	AudienceAll = "all"
	AudienceDMs = "dms"
	// only whoever made it (a dice roll for themselves), or them and the DMs
	AudienceSelf    = "self"
	AudienceSelfDMs = "self_dms"
)

// Event is a table event as the log holds it: the full payload, before any viewer's filtering. Seq is
// 0 for a live message (a ping).
type Event struct {
	CampaignID uuid.UUID       `json:"campaign_id"`
	Seq        int64           `json:"seq"`
	SceneID    *uuid.UUID      `json:"scene_id"`
	Type       string          `json:"type"`
	Audience   string          `json:"audience"`
	Payload    json.RawMessage `json:"payload"`
	ActorID    *uuid.UUID      `json:"actor_id"`
	CreatedAt  time.Time       `json:"created_at"`
}

func eventFromRow(campaignID uuid.UUID, row db.EventsAfterRow) Event {
	return Event{CampaignID: campaignID, Seq: row.Seq, SceneID: row.SceneID, Type: row.Type, Audience: row.Audience,
		Payload: row.Payload, ActorID: &row.CreatedBy, CreatedAt: row.CreatedAt.Time}
}

// TokenRecord is a token as events carry it: everything, including what only DMs see, and what a
// character token takes from the sheet.
type TokenRecord struct {
	ID                    uuid.UUID  `json:"id"`
	SceneID               uuid.UUID  `json:"scene_id"`
	Kind                  string     `json:"kind"`
	CharacterID           *uuid.UUID `json:"character_id"`
	ControllerCharacterID *uuid.UUID `json:"controller_character_id"`
	// the true name; null on a character token that uses the sheet's
	Name *string `json:"name"`
	// the sheet's name, on a character token
	CharacterName     *string `json:"character_name"`
	PlayerName        *string `json:"player_name"`
	Number            *int32  `json:"number"`
	Disposition       string  `json:"disposition"`
	PlayerDisposition *string `json:"player_disposition"`
	ImageURL          *string `json:"image_url"`
	CharacterPortrait string  `json:"character_portrait,omitempty"`
	X                 float64 `json:"x"`
	Y                 float64 `json:"y"`
	SizeCells         float64 `json:"size_cells"`
	Layer             string  `json:"layer"`
	// access.SeenByEveryone or SeenByPlayersOfIt
	SeenBy string `json:"seen_by,omitempty"`
	// the catalog monster it was placed from (DMs only)
	MonsterID *uuid.UUID `json:"monster_id,omitempty"`
	// hit points, effects and the rest: a character's (once anyone changed them or opened its card) or
	// a marker's own
	Play *PlayState `json:"play,omitempty"`
	// the scenes the players of its character are on (away.go); null: it never looks away
	PlayersAt []uuid.UUID `json:"players_at"`
}

func tokenRecord(r db.SceneTokenRow) TokenRecord {
	out := TokenRecord{ID: r.ID, SceneID: r.SceneID, Kind: r.Kind, CharacterID: r.CharacterID,
		ControllerCharacterID: r.ControllerCharacterID, Name: r.Name, CharacterName: r.CharacterName,
		PlayerName: r.PlayerName, Number: r.Number, Disposition: r.Disposition, PlayerDisposition: r.PlayerDisposition,
		ImageURL: r.ImageUrl, CharacterPortrait: r.CharacterPortrait, X: r.X, Y: r.Y, SizeCells: r.SizeCells, Layer: r.Layer,
		SeenBy: r.SeenBy, MonsterID: r.MonsterID, PlayersAt: r.PlayersAt}
	switch {
	// hp_temp is NOT NULL in the table, so it's null here only when the character has no state row
	case r.CharacterID != nil && r.HpTemp != nil:
		play := PlayState{Current: r.HpCurrent, Max: r.HpMax, Temp: *r.HpTemp, ArmorClass: r.ArmorClass,
			Effects: parseEffects(r.Effects), ConcentratingOn: r.ConcentratingOn,
			ConcentrationSaveDC: r.ConcentrationSaveDc, SlotsUsed: r.SlotsUsed, UsesUsed: parseUses(r.UsesUsed)}
		if r.Stable != nil {
			play.Stable = *r.Stable
		}
		if r.PactSlotsUsed != nil {
			play.PactSlotsUsed = *r.PactSlotsUsed
		}
		for _, n := range []struct {
			v   *int16
			dst *int16
		}{{r.Exhaustion, &play.Exhaustion}, {r.DeathSuccesses, &play.DeathSuccesses}, {r.DeathFailures, &play.DeathFailures}} {
			if n.v != nil {
				*n.dst = *n.v
			}
		}
		out.Play = &play
	case r.CharacterID == nil:
		play := PlayState{Current: r.TokenHpCurrent, Max: r.TokenHpMax, Temp: r.TokenHpTemp,
			ArmorClass: r.TokenArmorClass, Effects: parseEffects(r.TokenEffects)}
		out.Play = &play
	}
	return out
}

func tokenRecordFromList(r db.SceneTokensRow) TokenRecord { return tokenRecord(db.SceneTokenRow(r)) }

// Payloads, as stored.
type (
	tokenPayload struct {
		Token TokenRecord `json:"token"`
		// on token.updated: the layer and seen_by before, so players can be told it appeared or vanished
		PreviousLayer  string `json:"previous_layer,omitempty"`
		PreviousSeenBy string `json:"previous_seen_by,omitempty"`
		// on a marker's token.updated for its play state: the state before (for undo, and so viewers
		// who don't see what changed aren't sent it)
		Previous *PlayState `json:"previous,omitempty"`
		// as Previous, for a change health.undo doesn't take back
		Before *PlayState `json:"before,omitempty"`
	}
	movePayload struct {
		TokenID uuid.UUID `json:"token_id"`
		X       float64   `json:"x"`
		Y       float64   `json:"y"`
		// a DM's move allowing a player's move.request
		RequestID *uuid.UUID `json:"request_id,omitempty"`
		// who may see it, so each stream sends it only to them (not sent on: Viewer.Apply)
		Sight *tokenSight `json:"sight,omitempty"`
	}
	// wentEnd: one end of a trip through a link; x, y the tile's (where it went in) or where it landed
	wentEnd struct {
		SceneID     uuid.UUID `json:"scene_id"`
		X           float64   `json:"x"`
		Y           float64   `json:"y"`
		Description string    `json:"description"`
	}
	wentPayload struct {
		TokenID uuid.UUID `json:"token_id"`
		LinkID  uuid.UUID `json:"link_id"`
		// the link's players setting, so a hidden one's ends aren't named to them (not sent on)
		LinkPlayers string      `json:"link_players,omitempty"`
		From        wentEnd     `json:"from"`
		To          wentEnd     `json:"to"`
		Sight       *tokenSight `json:"sight,omitempty"`
	}
	removePayload struct {
		TokenID uuid.UUID   `json:"token_id"`
		Layer   string      `json:"layer"`
		Sight   *tokenSight `json:"sight,omitempty"`
	}
	// tokenSight is what decides who sees a token (access.Token), for an event that doesn't carry the token
	tokenSight struct {
		Layer                 string     `json:"layer,omitempty"`
		CharacterID           *uuid.UUID `json:"character_id,omitempty"`
		ControllerCharacterID *uuid.UUID `json:"controller_character_id,omitempty"`
		SeenBy                string     `json:"seen_by,omitempty"`
	}
	scenePayload struct {
		Scene SceneView `json:"scene"`
	}
	trashPayload struct {
		SceneIDs []uuid.UUID `json:"scene_ids"`
	}
	startSavedPayload struct {
		StartSavedAt string `json:"start_saved_at"`
		// how many tokens it holds
		Tokens int64 `json:"tokens"`
	}
	activatedPayload struct {
		SceneID         *uuid.UUID  `json:"scene_id"`
		PreviousSceneID *uuid.UUID  `json:"previous_scene_id,omitempty"`
		MovedBack       []uuid.UUID `json:"moved_back,omitempty"`
	}
	memberMovedPayload struct {
		UserID uuid.UUID `json:"user_id"`
		// null: back to the active scene
		SceneID *uuid.UUID `json:"scene_id"`
	}
	memberPayload struct {
		UserID uuid.UUID `json:"user_id"`
		Role   string    `json:"role,omitempty"`
	}
	pingPayload struct {
		X      float64   `json:"x"`
		Y      float64   `json:"y"`
		UserID uuid.UUID `json:"user_id"`
	}
	// the character's tokens on every scene when its access changed: the token itself (IsCharacter),
	// or a marker it controls
	accessPayload struct {
		CharacterID uuid.UUID            `json:"character_id"`
		Tokens      []accessChangedToken `json:"tokens"`
	}
	accessChangedToken struct {
		ID          uuid.UUID `json:"id"`
		SceneID     uuid.UUID `json:"scene_id"`
		Layer       string    `json:"layer"`
		SeenBy      string    `json:"seen_by,omitempty"`
		IsCharacter bool      `json:"is_character"`
		// a token hidden from players: what a player who now plays it is sent (token.added). Absent in
		// events logged before it was added
		Record *TokenRecord `json:"record,omitempty"`
	}
	canMoveChange struct {
		TokenID uuid.UUID `json:"token_id"`
		CanMove bool      `json:"can_move"`
	}
)

// tokenAudience: DMs only for a token no player may see, before or after; else everyone, and each stream
// keeps it from the players who mayn't (Viewer.Apply).
func tokenAudience(tokens ...access.Token) string {
	for _, t := range tokens {
		if !t.HiddenFromPlayers() || t.PlayedBySomeone() {
			return AudienceAll
		}
	}
	return AudienceDMs
}

func sightOf(t access.Token) *tokenSight {
	return &tokenSight{Layer: t.Layer, CharacterID: t.CharacterID, ControllerCharacterID: t.ControllerCharacterID,
		SeenBy: t.SeenBy}
}

// token is the access facts of an event's token. An event from before sight was sent has none: its
// audience kept it from players already (DM layer tokens went to DMs only)
func (s *tokenSight) token(id uuid.UUID) access.Token {
	if s == nil {
		return access.Token{ID: id}
	}
	return access.Token{ID: id, Layer: s.Layer, CharacterID: s.CharacterID, ControllerCharacterID: s.ControllerCharacterID,
		SeenBy: s.SeenBy}
}
