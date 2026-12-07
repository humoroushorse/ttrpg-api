package access

import (
	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/httpx"
)

// Who may see which scene and move which token at a campaign's table. Campaign.Can covers the rest
// (ViewTable, ManageScenes, PlaceTokens). What a viewer sees of a token they may see (its true name,
// its disposition) is decided by internal/tabletop.

// SceneVisible reports whether the caller may see a scene of this campaign: DMs any, players only
// current, the scene they're on (where a DM moved them, else the active scene; nil when neither is set).
func (c Campaign) SceneVisible(scene uuid.UUID, current *uuid.UUID) bool {
	switch c.Role {
	case DM:
		return true
	case Player:
		return current != nil && *current == scene
	}
	return false
}

// RequireScene is nil when the caller may see the scene. A player asking for another scene gets a 404
// for it, as if it didn't exist, so they can't learn what else the DM has prepared.
func (c Campaign) RequireScene(scene uuid.UUID, current *uuid.UUID) error {
	if c.SceneVisible(scene, current) {
		return nil
	}
	if c.Role == None {
		return httpx.NotFound("Campaign %s not found", c.ID)
	}
	return httpx.NotFound("Scene %s not found", scene)
}

// Token layers. Players are never sent the DM layer's tokens, except ones they play.
const (
	LayerTokens = "tokens"
	LayerDM     = "dm"
)

// Who sees a token besides the DMs and whoever plays it (docs/vtt/lld-dnd.md, "Who sees a token").
const (
	SeenByEveryone    = "everyone"
	SeenByPlayersOfIt = "players_of_it"
)

// Token is what decides who may see and move a token.
type Token struct {
	ID    uuid.UUID
	Layer string
	// the character the token is
	CharacterID *uuid.UUID
	// on a marker: the character whose player moves it (a familiar, a summon)
	ControllerCharacterID *uuid.UUID
	// SeenByEveryone (also when empty) or SeenByPlayersOfIt
	SeenBy string
}

// plays: the token is a character the caller may edit, or a marker one controls. editable comes from
// EditableCharacters.
func plays(t Token, editable map[uuid.UUID]bool) bool {
	switch {
	case t.CharacterID != nil:
		return editable[*t.CharacterID]
	case t.ControllerCharacterID != nil:
		return editable[*t.ControllerCharacterID]
	}
	return false
}

// HiddenFromPlayers: some players aren't sent it (those who don't play it).
func (t Token) HiddenFromPlayers() bool {
	return t.Layer == LayerDM || t.SeenBy == SeenByPlayersOfIt
}

// PlayedBySomeone: a player may play it, so it's never a DMs-only token.
func (t Token) PlayedBySomeone() bool {
	return t.CharacterID != nil || t.ControllerCharacterID != nil
}

// TokenVisible reports whether the caller may know the token is there: DMs always; players one they play,
// whatever its layer, and otherwise one on the tokens layer that everyone sees.
func (c Campaign) TokenVisible(t Token, editable map[uuid.UUID]bool) bool {
	switch c.Role {
	case DM:
		return true
	case Player:
		return plays(t, editable) || !t.HiddenFromPlayers()
	}
	return false
}

// CharacterFacts is what EditableCharacters needs about one of the campaign's characters.
type CharacterFacts struct {
	ID      uuid.UUID
	OwnerID uuid.UUID
	// the caller is on its editor list
	Editor bool
}

// EditableCharacters is the set of characters the caller may edit (Character.Can(EditBuild)), out of
// the campaign's characters, so a whole scene's can_move comes from one query.
func EditableCharacters(userID uuid.UUID, characters []CharacterFacts) map[uuid.UUID]bool {
	out := make(map[uuid.UUID]bool, len(characters))
	for _, f := range characters {
		if CharacterFrom(f.ID, userID, f.OwnerID, f.Editor, nil, nil, nil, nil).Can(EditBuild) {
			out[f.ID] = true
		}
	}
	return out
}

// CanMoveToken reports whether the caller may move the token: DMs any; players a visible token of a
// character they may edit, or a marker such a character controls. editable comes from
// EditableCharacters.
func (c Campaign) CanMoveToken(t Token, editable map[uuid.UUID]bool) bool {
	switch c.Role {
	case DM:
		return true
	case Player:
		return plays(t, editable)
	}
	return false
}

// TablePlacement is what a table's settings let players put on it themselves. DMs place anything.
type TablePlacement struct {
	// players place their own characters' tokens (arrival "players")
	OwnCharacters bool
	// players place markers controlled by characters they edit, and remove them (summons, familiars)
	Summons bool
}

// CanPlaceCharacter reports whether the caller may put the character's token on a scene they can see:
// DMs any; players a character they may edit, when the table lets players place their own.
func (c Campaign) CanPlaceCharacter(characterID uuid.UUID, editable map[uuid.UUID]bool, p TablePlacement) bool {
	switch c.Role {
	case DM:
		return true
	case Player:
		return p.OwnCharacters && editable[characterID]
	}
	return false
}

// CanSummon reports whether the caller may place or remove a marker controlled by controller: DMs any
// marker; players one controlled by a character they may edit, when the table allows summons.
func (c Campaign) CanSummon(controller *uuid.UUID, editable map[uuid.UUID]bool, p TablePlacement) bool {
	switch c.Role {
	case DM:
		return true
	case Player:
		return p.Summons && controller != nil && editable[*controller]
	}
	return false
}

// RequirePlaceCharacter is nil when the caller may place the character's token.
func (c Campaign) RequirePlaceCharacter(characterID uuid.UUID, editable map[uuid.UUID]bool, p TablePlacement) error {
	if c.CanPlaceCharacter(characterID, editable, p) {
		return nil
	}
	if c.Role == None {
		return httpx.NotFound("Campaign %s not found", c.ID)
	}
	if !p.OwnCharacters {
		return httpx.Forbidden("only the campaign's DMs place characters at this table")
	}
	return httpx.Forbidden("players place only characters they can edit")
}

// RequireSummon is nil when the caller may place or remove the marker.
func (c Campaign) RequireSummon(controller *uuid.UUID, editable map[uuid.UUID]bool, p TablePlacement) error {
	if c.CanSummon(controller, editable, p) {
		return nil
	}
	if c.Role == None {
		return httpx.NotFound("Campaign %s not found", c.ID)
	}
	if !p.Summons {
		return httpx.Forbidden("only the campaign's DMs place markers at this table")
	}
	return httpx.Forbidden("players place and remove only markers controlled by a character they can edit")
}

// RequireMoveToken is nil when the caller may move the token, else the error to answer with. A
// DM-layer token is a 404 to players, since they mustn't learn it's there.
func (c Campaign) RequireMoveToken(t Token, editable map[uuid.UUID]bool) error {
	if c.CanMoveToken(t, editable) {
		return nil
	}
	if c.Role == None {
		return httpx.NotFound("Campaign %s not found", c.ID)
	}
	if !c.TokenVisible(t, editable) {
		return httpx.NotFound("Token %s not found", t.ID)
	}
	return httpx.Forbidden("only the campaign's DMs and whoever controls the token can move it")
}
