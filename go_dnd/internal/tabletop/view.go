package tabletop

import (
	"encoding/json"
	"reflect"
	"time"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// What each viewer may see. The rules live here, in one place, and both the state route and the
// stream use them, so a player's copy never carries a token's true name, a hidden disposition, the DM
// layer, the scene tree, or another scene's events.

// SceneView is a scene as the API returns it (VttScene).
type SceneView struct {
	ID                uuid.UUID          `json:"id"`
	CampaignID        uuid.UUID          `json:"campaign_id"`
	ParentID          *uuid.UUID         `json:"parent_id"`
	SortOrder         int32              `json:"sort_order"`
	Name              string             `json:"name"`
	BackgroundSources []BackgroundSource `json:"background_sources"`
	GridType          string             `json:"grid_type"`
	WidthCells        int32              `json:"width_cells"`
	HeightCells       int32              `json:"height_cells"`
	CellPx            float64            `json:"cell_px"`
	GridOffsetX       float64            `json:"grid_offset_x"`
	GridOffsetY       float64            `json:"grid_offset_y"`
	GridDistance      float64            `json:"grid_distance"`
	GridUnits         string             `json:"grid_units"`
	Settings          SceneSettings      `json:"settings"`
	// DMs only: when its start layout was saved; null when it has none
	StartSavedAt *string `json:"start_saved_at"`
	// in the trash since (DMs' trash list only); absent on a live scene
	DeletedAt *string `json:"deleted_at,omitempty"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

func sceneView(s db.DndVttScene) SceneView {
	sources := []BackgroundSource{}
	_ = json.Unmarshal(s.BackgroundSources, &sources)
	out := SceneView{ID: s.ID, CampaignID: s.CampaignID, ParentID: s.ParentID, SortOrder: s.SortOrder, Name: s.Name,
		BackgroundSources: sources, GridType: s.GridType, WidthCells: s.WidthCells, HeightCells: s.HeightCells,
		CellPx: s.CellPx, GridOffsetX: s.GridOffsetX, GridOffsetY: s.GridOffsetY, GridDistance: s.GridDistance,
		GridUnits: s.GridUnits, Settings: parseSettings(s.Settings),
		CreatedAt: httpx.Timestamp(s.CreatedAt.Time), UpdatedAt: httpx.Timestamp(s.UpdatedAt.Time)}
	if s.StartSavedAt.Valid {
		at := httpx.Timestamp(s.StartSavedAt.Time)
		out.StartSavedAt = &at
	}
	if s.DeletedAt.Valid {
		at := httpx.Timestamp(s.DeletedAt.Time)
		out.DeletedAt = &at
	}
	return out
}

// TokenView is a token as one viewer may see it (VttToken).
type TokenView struct {
	ID                    uuid.UUID  `json:"id"`
	SceneID               uuid.UUID  `json:"scene_id"`
	Kind                  string     `json:"kind"`
	CharacterID           *uuid.UUID `json:"character_id"`
	ControllerCharacterID *uuid.UUID `json:"controller_character_id"`
	Name                  string     `json:"name"`
	Number                *int32     `json:"number"`
	Disposition           string     `json:"disposition"`
	ImageURL              *string    `json:"image_url"`
	X                     float64    `json:"x"`
	Y                     float64    `json:"y"`
	SizeCells             float64    `json:"size_cells"`
	Layer                 string     `json:"layer"`
	CanMove               bool       `json:"can_move"`
	// not seen by everyone (only whoever plays it, and the DMs); sent only to them
	SeenBy *string `json:"seen_by,omitempty"`
	// DMs only: what players see instead
	PlayerName        *string `json:"player_name,omitempty"`
	PlayerDisposition *string `json:"player_disposition,omitempty"`
	// DMs only: a player sent it could look the monster up
	MonsterID *uuid.UUID `json:"monster_id,omitempty"`
	// a character token's hit points (numbers for the DMs and its editors, a cue for others) and conditions
	Health *Health `json:"health,omitempty"`
	// none of its players is on its scene (away.go); DMs also get the scenes they're on
	Away   bool        `json:"away,omitempty"`
	AwayIn []uuid.UUID `json:"away_in,omitempty"`
}

// Viewer is who a copy of the table is built for. Current and Active change as the stream applies
// scene.activated and member.moved, so later events are filtered by where the viewer is now.
type Viewer struct {
	UserID   uuid.UUID
	Campaign access.Campaign
	// the campaign's active scene, and the viewer's scene when a DM moved them elsewhere
	Active, Moved *uuid.UUID
	// player view (viewing.go): the scene the DM has open, which the viewer stays on wherever the player goes, and
	// the DM, whose stream it is: it ends when they're no longer a DM
	Pinned   *uuid.UUID
	ViewedBy uuid.UUID
	// the campaign's live characters, and the ones the viewer may edit (access.EditableCharacters)
	Known, Editable map[uuid.UUID]bool
	// the DM's curtain is down, and lifted for the viewer (curtain.go); kept current by curtain.changed
	Curtain, Lifted bool
	// the table's settings: what players see of markers' health (kept current by table.updated)
	Table TableSettings
	// combatant_known for the viewer's scene, grown as combatants come into view
	KnownCombatants map[uuid.UUID]bool
	// Editable before the last SetCharacters, until the next Apply: what character.access_changed
	// compares with
	editableBefore map[uuid.UUID]bool
	// players: the fights they play a combatant in (encounter -> their combatants, and its scene), followed
	// from any scene (fights_elsewhere.go)
	fights      map[uuid.UUID]map[uuid.UUID]bool
	fightScenes map[uuid.UUID]uuid.UUID
}

// NewViewer builds a viewer from the table state and the campaign's characters.
func NewViewer(userID uuid.UUID, who access.Campaign, active, moved *uuid.UUID, characters []db.CampaignCharacterEditorsRow) *Viewer {
	v := &Viewer{UserID: userID, Campaign: who, Active: active, Moved: moved}
	v.SetCharacters(characters)
	return v
}

// SetCharacters (re)loads what can_move needs.
func (v *Viewer) SetCharacters(rows []db.CampaignCharacterEditorsRow) {
	facts := make([]access.CharacterFacts, len(rows))
	v.Known = make(map[uuid.UUID]bool, len(rows))
	for i, r := range rows {
		facts[i] = access.CharacterFacts{ID: r.CharacterID, OwnerID: r.OwnerID, Editor: r.Editor}
		v.Known[r.CharacterID] = true
	}
	v.editableBefore = v.Editable
	v.Editable = access.EditableCharacters(v.UserID, facts)
}

// DM reports whether the viewer is one of the campaign's DMs.
func (v *Viewer) DM() bool { return v.Campaign.Role == access.DM }

// Current is the scene the viewer is on: a player view's, else where a DM moved them, else the active scene.
func (v *Viewer) Current() *uuid.UUID {
	if v.Pinned != nil {
		return v.Pinned
	}
	if v.Moved != nil {
		return v.Moved
	}
	return v.Active
}

// Scene is a scene as the viewer may see it: players don't get its place in the tree or whether it has
// a start layout.
func (v *Viewer) Scene(s SceneView) SceneView {
	if !v.DM() {
		s.ParentID, s.SortOrder, s.StartSavedAt = nil, 0, nil
	}
	return s
}

func tokenAccess(t db.DndVttSceneToken) access.Token {
	return access.Token{ID: t.ID, Layer: t.Layer, CharacterID: t.CharacterID, ControllerCharacterID: t.ControllerCharacterID,
		SeenBy: t.SeenBy}
}

func accessToken(t TokenRecord) access.Token {
	return access.Token{ID: t.ID, Layer: t.Layer, CharacterID: t.CharacterID, ControllerCharacterID: t.ControllerCharacterID,
		SeenBy: t.SeenBy}
}

// Token is the token as the viewer may see it; false when they may not know it's there.
func (v *Viewer) Token(t TokenRecord) (TokenView, bool) {
	if !v.Campaign.TokenVisible(accessToken(t), v.Editable) {
		return TokenView{}, false
	}
	name := ""
	switch {
	case t.Name != nil:
		name = *t.Name
	case t.CharacterName != nil:
		name = *t.CharacterName
	}
	image := t.ImageURL
	if image == nil && t.CharacterPortrait != "" {
		portrait := t.CharacterPortrait
		image = &portrait
	}
	out := TokenView{ID: t.ID, SceneID: t.SceneID, Kind: t.Kind, CharacterID: t.CharacterID,
		ControllerCharacterID: t.ControllerCharacterID, Name: name, Number: t.Number, Disposition: t.Disposition,
		ImageURL: image, X: t.X, Y: t.Y, SizeCells: t.SizeCells, Layer: t.Layer,
		CanMove: v.Campaign.CanMoveToken(accessToken(t), v.Editable), Away: isAway(t.PlayersAt, t.SceneID)}
	if t.SeenBy != "" && t.SeenBy != access.SeenByEveryone {
		seenBy := t.SeenBy
		out.SeenBy = &seenBy
	}
	if t.Play != nil {
		h := t.Play.view(v.sightOf(t.CharacterID, t.ControllerCharacterID))
		out.Health = &h
	}
	if v.DM() {
		out.PlayerName, out.PlayerDisposition, out.MonsterID = t.PlayerName, t.PlayerDisposition, t.MonsterID
		if out.Away {
			out.AwayIn = t.PlayersAt
		}
		return out, true
	}
	if t.PlayerName != nil {
		// a hidden identity hides the picture too: a vampire's portrait gives it away
		out.Name, out.ImageURL = *t.PlayerName, nil
	}
	if t.PlayerDisposition != nil {
		out.Disposition = *t.PlayerDisposition
	}
	return out, true
}

// Outgoing is one stream message: `id: Seq` (none when 0), `event: Type`, `data: Data`.
type Outgoing struct {
	Seq  int64
	Type string
	Data EventView
}

// EventView is the data of a stream message (VttEvent).
type EventView struct {
	Seq       int64      `json:"seq,omitempty"`
	Type      string     `json:"type"`
	SceneID   *uuid.UUID `json:"scene_id"`
	ActorID   *uuid.UUID `json:"actor_id"`
	CreatedAt string     `json:"created_at"`
	Payload   any        `json:"payload"`
}

// StreamAction is what an event does to the stream besides what it sends.
type StreamAction int

const (
	Continue StreamAction = iota
	// the viewer's role changed: send `reload` and close, so they load the state as their new role
	ReloadAndClose
	// the viewer's side of the curtain changed: send `reload` and close, so they load what they see now
	ReloadForCurtain
	// the viewer left, or the campaign is gone
	Close
)

// NeedsCharacters reports whether the viewer's can_move facts are out of date for the event: it names a
// character they don't know (one that just joined), or a character whose editors or owner changed. The
// stream reloads them before building the event.
func (v *Viewer) NeedsCharacters(e Event) bool {
	if e.Type == CharacterAccessChanged {
		return !v.DM() // DMs move every token, whoever edits it
	}
	if e.Type == ItemsChanged || e.Type == ItemsRecharged {
		// a character that joined since the stream opened: whether the viewer edits it
		var p itemsChangedPayload
		return !v.DM() && json.Unmarshal(e.Payload, &p) == nil && !v.Known[p.CharacterID]
	}
	if e.Type != TokenAdded && e.Type != TokenUpdated {
		return false
	}
	var p tokenPayload
	if json.Unmarshal(e.Payload, &p) != nil {
		return false
	}
	for _, id := range []*uuid.UUID{p.Token.CharacterID, p.Token.ControllerCharacterID} {
		if id != nil && !v.Known[*id] {
			return true
		}
	}
	return false
}

// Apply builds the viewer's copy of e and updates where the viewer is. It returns nothing to send
// when the event isn't for them.
func (v *Viewer) Apply(e Event) ([]Outgoing, StreamAction) {
	out := func(typ string, payload any) []Outgoing {
		return []Outgoing{{Seq: e.Seq, Type: typ, Data: EventView{Seq: e.Seq, Type: typ, SceneID: e.SceneID,
			ActorID: e.ActorID, CreatedAt: httpx.Timestamp(e.CreatedAt), Payload: payload}}}
	}
	raw := json.RawMessage(e.Payload)
	// only for the event the facts were reloaded for
	editableBefore := v.editableBefore
	v.editableBefore = nil

	// events that move the viewer, or end the stream, before any filtering
	switch e.Type {
	case SceneActivated:
		var p activatedPayload
		_ = json.Unmarshal(e.Payload, &p)
		v.Active, v.Moved = p.SceneID, nil
		if v.DM() {
			return out(e.Type, raw), Continue
		}
		if v.Curtained() {
			return nil, Continue // they load the scene they're on when it lifts
		}
		return out(e.Type, activatedPayload{SceneID: v.Current()}), Continue
	case MemberMoved:
		var p memberMovedPayload
		_ = json.Unmarshal(e.Payload, &p)
		if p.UserID == v.UserID {
			v.Moved = p.SceneID
			if v.Curtained() {
				return nil, Continue
			}
			return out(e.Type, memberMovedPayload{UserID: p.UserID, SceneID: v.Current()}), Continue
		}
		if v.DM() {
			return out(e.Type, raw), Continue
		}
		return nil, Continue
	case MemberUpdated:
		var p memberPayload
		_ = json.Unmarshal(e.Payload, &p)
		if v.Pinned != nil && p.UserID == v.ViewedBy && access.Role(p.Role) != access.DM {
			return out(e.Type, raw), ReloadAndClose
		}
		if p.UserID == v.UserID && access.Role(p.Role) != v.Campaign.Role {
			return out(e.Type, raw), ReloadAndClose
		}
		return out(e.Type, raw), Continue
	case MemberLeft:
		var p memberPayload
		_ = json.Unmarshal(e.Payload, &p)
		if p.UserID == v.UserID || (v.Pinned != nil && p.UserID == v.ViewedBy) {
			return out(e.Type, raw), Close
		}
		return out(e.Type, raw), Continue
	case CampaignDeleted:
		return out(e.Type, raw), Close
	case CurtainChanged:
		was := v.behindCurtain()
		changed := v.applyCurtain(e)
		if v.DM() {
			return out(e.Type, raw), Continue
		}
		if v.Pinned != nil && v.behindCurtain() != was {
			// a player view shows no curtain, but its banner says whether the player sees one
			return nil, ReloadForCurtain
		}
		if changed {
			return nil, ReloadForCurtain
		}
		return nil, Continue
	}

	if !v.sees(e) {
		return nil, Continue
	}
	following := isEncounterEvent(e.Type) && v.followsFight(e)
	if v.Curtained() && !v.passesCurtain(e) {
		return nil, v.curtainedAccessChanged(e, editableBefore)
	}
	// a scene's events go to players on that scene, and its fight's to those in it; DMs get every scene's
	if e.SceneID != nil && !v.DM() {
		current := v.Current()
		if (current == nil || *current != *e.SceneID) && !following {
			return nil, Continue
		}
	}

	switch e.Type {
	case TokenAdded:
		var p tokenPayload
		if json.Unmarshal(e.Payload, &p) != nil {
			return nil, Continue
		}
		if t, ok := v.Token(p.Token); ok {
			return out(e.Type, map[string]any{"token": t}), Continue
		}
		return nil, Continue
	case TokenUpdated:
		var p tokenPayload
		if json.Unmarshal(e.Payload, &p) != nil {
			return nil, Continue
		}
		before := p.Token
		if p.PreviousLayer != "" {
			before.Layer = p.PreviousLayer
		}
		if p.PreviousSeenBy != "" {
			before.SeenBy = p.PreviousSeenBy
		}
		if p.Previous != nil {
			before.Play = p.Previous
		} else if p.Before != nil {
			before.Play = p.Before
		}
		t, visible := v.Token(p.Token)
		was, wasVisible := v.Token(before)
		switch {
		case visible && wasVisible && (p.Previous != nil || p.Before != nil) && reflect.DeepEqual(t, was):
			// a marker's play state changed in a way this viewer doesn't see (its hit points, for a player
			// who sees only the cue): nothing to send, so the hits can't be counted
			return nil, Continue
		case visible && wasVisible:
			return out(e.Type, map[string]any{"token": t}), Continue
		case visible:
			return out(TokenAdded, map[string]any{"token": t}), Continue
		case wasVisible:
			return out(TokenRemoved, removePayload{TokenID: p.Token.ID}), Continue
		}
		return nil, Continue
	case TokenMoved:
		var p movePayload
		if json.Unmarshal(e.Payload, &p) != nil || !v.Campaign.TokenVisible(p.Sight.token(p.TokenID), v.Editable) {
			return nil, Continue
		}
		return out(e.Type, movePayload{TokenID: p.TokenID, X: p.X, Y: p.Y, RequestID: p.RequestID}), Continue
	case TokenWent:
		var p wentPayload
		if json.Unmarshal(e.Payload, &p) != nil || !v.Campaign.TokenVisible(p.Sight.token(p.TokenID), v.Editable) {
			return nil, Continue
		}
		hidden := p.LinkPlayers == "hidden"
		p.Sight, p.LinkPlayers = nil, ""
		if !v.DM() {
			// a player is told the end on their scene, and nothing of a link hidden from them
			if hidden || e.SceneID == nil || *e.SceneID != p.From.SceneID {
				p.From.Description = ""
			}
			if hidden || e.SceneID == nil || *e.SceneID != p.To.SceneID {
				p.To.Description = ""
			}
		}
		return out(e.Type, p), Continue
	case TokenRemoved:
		var p removePayload
		_ = json.Unmarshal(e.Payload, &p)
		if !v.Campaign.TokenVisible(p.Sight.token(p.TokenID), v.Editable) {
			return nil, Continue
		}
		return out(e.Type, map[string]any{"token_id": p.TokenID}), Continue
	case SceneCreated, SceneUpdated:
		var p scenePayload
		if json.Unmarshal(e.Payload, &p) != nil {
			return nil, Continue
		}
		return out(e.Type, scenePayload{Scene: v.Scene(p.Scene)}), Continue
	case MoveRefused:
		if !v.moveRefusedFor(e) {
			return nil, Continue
		}
		return out(e.Type, raw), Continue
	case SpellStarted, SpellUpdated, SpellEnded, SpellCastInstant:
		if !v.spellEvent(e) {
			return nil, Continue
		}
		return out(e.Type, raw), Continue
	case CharacterUpdated:
		// each viewer's copy, sent only when what they see of it changed
		var p characterUpdatedPayload
		if json.Unmarshal(e.Payload, &p) != nil {
			return nil, Continue
		}
		s := v.sightOf(&p.CharacterID, nil)
		now := p.State.view(s)
		if !p.Concentration && reflect.DeepEqual(now, p.prior().view(s)) {
			return nil, Continue
		}
		return out(e.Type, map[string]any{"character_id": p.CharacterID, "health": now}), Continue
	case TableUpdated:
		var p tableSettingsPayload
		if json.Unmarshal(e.Payload, &p) != nil {
			return out(e.Type, raw), Continue
		}
		// markers' health as players see it changes from here; their tabs load the tokens again
		// (dnd-vtt-table.store), as only they know what they loaded with
		v.Table = p.Settings
		return out(e.Type, raw), Continue
	case CharacterAccessChanged:
		// the stream reloaded v's facts (NeedsCharacters). DMs already see and move everything
		var p accessPayload
		if v.DM() || json.Unmarshal(e.Payload, &p) != nil {
			return nil, Continue
		}
		if editableBefore == nil {
			editableBefore = v.Editable // the reload failed: nothing changed for this stream
		}
		return v.accessChanged(e, p, editableBefore), Continue
	case TokenAway:
		if payload, ok := v.awayEvent(e); ok {
			return out(e.Type, payload), Continue
		}
		return nil, Continue
	case AreaAdded, AreaUpdated, AreaRemoved:
		if typ, payload, ok := v.areaEvent(e); ok {
			return out(typ, payload), Continue
		}
		return nil, Continue
	case LinkAdded, LinkUpdated, LinkRemoved:
		if typ, payload, ok := v.linkEvent(e); ok {
			return out(typ, payload), Continue
		}
		return nil, Continue
	case EncounterStarted, EncounterUpdated, EncounterTurned, EncounterEnded:
		if payload, ok := v.encounterEvent(e); ok {
			return out(e.Type, payload), Continue
		}
		return nil, Continue
	case ItemsChanged, ItemsRecharged:
		// a character's items: its editors' and the DMs'
		var p itemsChangedPayload
		if json.Unmarshal(e.Payload, &p) != nil || (!v.DM() && !v.Editable[p.CharacterID]) {
			return nil, Continue
		}
	}
	return out(e.Type, raw), Continue
}

// accessChanged: the character's tokens on the viewer's scene after who plays it changed. A hidden one
// they now play arrives (token.added), one they no longer see goes (token.removed), and the rest get
// their new can_move. Only the last message carries the seq, since the client skips a seq it has seen.
func (v *Viewer) accessChanged(e Event, p accessPayload, editableBefore map[uuid.UUID]bool) []Outgoing {
	current := v.Current()
	if current == nil {
		return nil
	}
	var outs []Outgoing
	send := func(typ string, payload any) {
		outs = append(outs, Outgoing{Type: typ, Data: EventView{Type: typ, SceneID: current, ActorID: e.ActorID,
			CreatedAt: httpx.Timestamp(e.CreatedAt), Payload: payload}})
	}
	changes := []canMoveChange{}
	for _, tok := range p.Tokens {
		if tok.SceneID != *current {
			continue
		}
		at := access.Token{ID: tok.ID, Layer: tok.Layer, SeenBy: tok.SeenBy}
		if tok.IsCharacter {
			at.CharacterID = &p.CharacterID
		} else {
			at.ControllerCharacterID = &p.CharacterID
		}
		was, now := v.Campaign.TokenVisible(at, editableBefore), v.Campaign.TokenVisible(at, v.Editable)
		switch {
		case now && !was && tok.Record != nil:
			if view, ok := v.Token(*tok.Record); ok {
				send(TokenAdded, map[string]any{"token": view})
			}
		case now:
			changes = append(changes, canMoveChange{TokenID: tok.ID, CanMove: v.Campaign.CanMoveToken(at, v.Editable)})
		case was:
			send(TokenRemoved, map[string]any{"token_id": tok.ID})
		}
	}
	if len(changes) > 0 {
		send(TokenCanMove, map[string]any{"tokens": changes})
	}
	if len(outs) > 0 {
		last := &outs[len(outs)-1]
		last.Seq, last.Data.Seq = e.Seq, e.Seq
	}
	return outs
}

// Live: false for a scene they aren't on, a DMs-only message, or anything behind the curtain (all live
// messages are a scene's: pings, a combatant down).
func (v *Viewer) Live(e Event) (Outgoing, bool) {
	if v.Curtained() || !v.sees(e) {
		return Outgoing{}, false
	}
	if e.SceneID != nil && !v.DM() {
		current := v.Current()
		if current == nil || *current != *e.SceneID {
			return Outgoing{}, false
		}
	}
	return Outgoing{Type: e.Type, Data: EventView{Type: e.Type, SceneID: e.SceneID, ActorID: e.ActorID,
		CreatedAt: httpx.Timestamp(e.CreatedAt), Payload: json.RawMessage(e.Payload)}}, true
}

// reloadMessage tells the client to load the state again and reconnect from its seq.
func reloadMessage(reason string) Outgoing {
	return Outgoing{Type: Reload, Data: EventView{Type: Reload, CreatedAt: httpx.Timestamp(time.Now()),
		Payload: map[string]string{"reason": reason}}}
}
