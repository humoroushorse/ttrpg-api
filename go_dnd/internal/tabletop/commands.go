package tabletop

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Each command's fields, besides type, command_id and scene_id.
var commandFields = map[string][]string{
	TokenMove:   {"token_id", "x", "y", "path", "request_id"},
	TokensMove:  {"moves"},
	TokenAdd:    {"kind", "character_id", "controller_character_id", "name", "player_name", "number", "disposition", "player_disposition", "image_url", "x", "y", "size_cells", "layer"},
	TokenUpdate: {"token_id", "controller_character_id", "name", "player_name", "number", "disposition", "player_disposition", "image_url", "size_cells", "layer", "seen_by"},
	TokenRemove: {"token_id"},
	PartyPlace:  {},
	Ping:        {"x", "y"},
}

func init() {
	// hit points, effects, concentration (play.go); fights (encounters.go); monsters (monsters.go); areas (areas.go);
	// shared measures (measures.go); saved markers (saved_markers.go); summons (summon_place.go); scene links (links.go);
	// active spells and slots (active_spells.go, slots.go); actions and movement (actions.go, movement.go); the dice
	// panel (dice.go); the campaign's clock (campaign_clock.go); items (item_use.go, item_recharge.go)
	for _, more := range []map[string][]string{playCommandFields, encounterCommandFields, monsterCommandFields,
		areaCommandFields, measureCommandFields, savedMarkerCommandFields, summonCommandFields, linkCommandFields,
		spellCommandFields, actionCommandFields, movementCommandFields, useCommandFields, diceCommandFields,
		clockCommandFields, itemCommandFields, saveCommandFields} {
		for typ, keys := range more {
			commandFields[typ] = keys
		}
	}
}

func allCommandFields() []string {
	all := []string{"type", "command_id", "scene_id"}
	for _, keys := range commandFields {
		for _, k := range keys {
			if !slices.Contains(all, k) {
				all = append(all, k)
			}
		}
	}
	return all
}

// PostVttCommand is POST /vtt/campaigns/{entity_id}/commands.
func (h *TableRoutes) PostVttCommand(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	f, err := readFields(r, allCommandFields()...)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var typ string
	var sceneID uuid.UUID
	var sceneGiven bool
	var commandID *uuid.UUID
	err = func() error {
		if present, err := f.decode("type", &typ, false); err != nil || !present {
			return firstErr(err, httpx.Unprocessable("type: field required"))
		}
		allowed, ok := commandFields[typ]
		if !ok {
			types := make([]string, 0, len(commandFields))
			for t := range commandFields {
				types = append(types, t)
			}
			sort.Strings(types)
			return httpx.Unprocessable("type must be one of %s", strings.Join(types, ", "))
		}
		var extra []string
		for key := range f {
			if key != "type" && key != "command_id" && key != "scene_id" && !slices.Contains(allowed, key) {
				extra = append(extra, key)
			}
		}
		if len(extra) > 0 {
			sort.Strings(extra)
			return httpx.Unprocessable("%s doesn't take %s", typ, strings.Join(extra, ", "))
		}
		var err error
		sceneGiven, err = f.decode("scene_id", &sceneID, false)
		if err != nil {
			return err
		}
		// a player behind the curtain doesn't know their scene: a change to a character is made on it
		if !sceneGiven && !characterCommand(typ, f) {
			return httpx.Unprocessable("scene_id: field required")
		}
		_, err = f.decode("command_id", &commandID, true)
		return err
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	if typ == Ping {
		h.ping(w, r, id, sceneID, f)
		return
	}
	if typ == MeasureDrag {
		h.measureDrag(w, r, id, sceneID, f)
		return
	}
	var out seqResult
	var live []Event
	err = h.write(ctx, id, access.ViewTable, func(q *db.Queries, who access.Campaign, st db.LockTableStateRow, userID uuid.UUID) ([]Event, error) {
		if commandID != nil {
			seq, err := q.CommandSeq(ctx, db.CommandSeqParams{CampaignID: id, CommandID: *commandID})
			if err == nil { // a retry of a command already applied
				out.Seq = &seq
				return nil, nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}
		scene, err := commandScene(ctx, q, who, st, id, userID, typ, f, sceneID, sceneGiven)
		if err != nil {
			return nil, err
		}
		c, err := newCommand(ctx, q, who, st, scene, userID, commandID, f, h.table.stats)
		if err != nil {
			return nil, err
		}
		if c.viewer.Curtained() && !characterCommand(typ, f) {
			return nil, httpx.Forbidden("the DM's curtain is down: only your characters can change")
		}
		c.allowNonSRD = h.cfg.AllowNonSRD
		c.spells = h.table.spells
		c.rolls = h.table.rolls
		var events []Event
		one := func(e Event, err error) ([]Event, error) { return []Event{e}, err }
		switch typ {
		case TokenMove:
			events, err = c.move()
		case TokensMove:
			events, err = c.moveMany()
		case AreaAdd:
			events, err = one(c.addArea())
		case AreaUpdate:
			events, err = one(c.updateArea())
		case AreaRemove:
			events, err = one(c.removeArea())
		case LinkAdd:
			events, err = one(c.addLink())
		case LinkUpdate:
			events, err = one(c.updateLink())
		case LinkRemove:
			events, err = one(c.removeLink())
		case LinkGo:
			events, err = c.goThroughLink()
		case SpellCast:
			events, err = c.castActiveSpell()
		case SpellPlace:
			events, err = c.placeSpell()
		case SpellCancel:
			events, err = c.cancelSpell()
		case SpellEnd:
			events, err = c.endSpell()
		case SlotsUpdate:
			events, err = one(c.updateSlots())
		case UseSet:
			events, err = one(c.setUse())
		case ActionTake:
			events, err = c.takeAction()
		case StandUp:
			events, err = c.standUp()
		case MoveRequest:
			events, err = c.requestMove()
		case MoveRefuse:
			events, err = c.refuseMove()
		case MoveUndo:
			events, err = c.undoMove()
		case Rest:
			events, err = c.rest()
		case DiceRoll:
			events, err = c.rollDice()
		case SheetRoll:
			events, err = c.rollSheet()
		case ClockSet:
			events, err = c.setWorldClock()
		case ClockNext:
			events, err = c.nextWorldClock()
		case ItemUndo:
			events, err = c.undoItems()
		case ItemRechargeRoll:
			events, err = c.rechargeItem()
		case MeasureShow:
			events, err = c.showMeasure()
		case MeasureClear:
			events, err = c.clearMeasure()
		case TokenAdd:
			events, err = c.add()
		case TokenUpdate:
			events, err = c.update()
		case TokenRemove:
			events, err = c.remove()
		case PartyPlace:
			events, err = c.placeParty()
		case MonsterPlace:
			events, err = c.placeMonsters()
		case SavedMarkerPlace:
			events, err = c.placeSaved()
		case SummonPlace:
			events, err = c.placeSummon()
		case HealthUpdate:
			events, err = one(c.updateHealth())
		case HealthUndo:
			events, err = one(c.undoHealth())
		case HealthRevive:
			events, err = c.revive()
		case SaveRoll:
			events, err = c.rollSave()
		case EffectAdd:
			if c.f.has("targets") {
				events, err = c.addEffects()
			} else {
				events, err = c.addEffect()
			}
		case EffectRemove:
			events, err = one(c.removeEffect())
		case ConcentrationDrop:
			events, err = c.dropConcentration()
		case EncounterStart:
			events, err = c.startEncounter()
		case EncounterEnd:
			events, err = c.endEncounter()
		case CombatantAdd:
			events, err = c.addCombatant()
		case CombatantRemove:
			events, err = c.removeCombatant()
		case InitiativeRoll:
			events, err = c.rollInitiative()
		case InitiativeSort:
			events, err = c.sortInitiative()
		case CombatantUpdate:
			events, err = c.updateCombatant()
		case TurnNext:
			events, err = c.nextTurnCommand()
		case TurnPrevious:
			events, err = c.previousTurnCommand()
		}
		if err != nil {
			return nil, err
		}
		// the last event's seq: the stream has them all once it reaches it. Null when nothing changed
		if len(events) > 0 {
			out.Seq = &events[len(events)-1].Seq
		}
		out.Token, out.Tokens, out.Warnings, out.Item = c.answer, c.placed, c.warnings, c.itemResult
		live = c.live
		return events, nil
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	for _, e := range live {
		h.table.hub.PublishLive(ctx, e)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// command is one saved command inside its transaction.
type command struct {
	ctx       context.Context
	q         *db.Queries
	f         fields
	who       access.Campaign
	scene     db.DndVttScene
	userID    uuid.UUID
	commandID *uuid.UUID
	viewer    *Viewer
	table     TableSettings
	stats     StatsFunc
	// a character's rolls from its sheet (roll.sheet)
	rolls playlog.BuildFunc
	// a character's spells and the rest of its lists, for its limited uses (use.set, rest)
	spells SpellsFunc
	// the table's state, locked: going through a link moves players, and makes a command for the far scene
	st db.LockTableStateRow
	// the active spell an area.add made by a cast belongs to, or that it's an instantaneous one's, gone with the turn
	areaOfSpell      *uuid.UUID
	areaEndsWithTurn bool
	// the token as the caller sees it, for token.add and token.update
	answer *TokenView
	// the tokens monster.place added, as the caller sees them
	placed []TokenView
	// TABLE_ALLOW_NON_SRD
	allowNonSRD bool
	// set while a turn ends effects and spells, so turn.previous can put back what it took
	ended       *[]endedEffect
	endedSpells *[]endedSpell
	// published after the commit, never saved
	live []Event
	// what the command did that the rules warn about (an action used twice, a move past its speed), for the answer
	warnings []string
	// the moves of this command, undone together
	batchID uuid.UUID
	// the move.request a DM's token.move allows
	requestID *uuid.UUID
	// what using an item did (action.take, spell.cast from one, item.recharge), for the answer
	itemResult *ItemUseResult
	// the Op-Id of a request from outside the table that writes one log entry (the sheet's initiative)
	logOpID *uuid.UUID
	// effect.add with targets: how many it names, and how many got it so far
	targetsPicked, targetsAdded int
}

// newCommand: f is empty for a command the API makes itself (a reset ending a fight).
func newCommand(ctx context.Context, q *db.Queries, who access.Campaign, st db.LockTableStateRow, scene db.DndVttScene,
	userID uuid.UUID, commandID *uuid.UUID, f fields, stats StatsFunc) (*command, error) {
	characters, err := q.CampaignCharacterEditors(ctx, db.CampaignCharacterEditorsParams{CampaignID: scene.CampaignID, UserID: userID})
	if err != nil {
		return nil, err
	}
	c := &command{ctx: ctx, q: q, f: f, who: who, scene: scene, userID: userID, commandID: commandID,
		viewer: NewViewer(userID, who, st.ActiveSceneID, st.MemberSceneID, characters),
		table:  parseTableSettings(st.Settings), stats: stats, st: st}
	c.viewer.Table = c.table
	c.viewer.Curtain, c.viewer.Lifted = st.Curtain, st.CurtainLifted
	return c, nil
}

func (c *command) event(d draft) (Event, error) {
	// a copy: the event keeps the pointer
	sceneID := c.scene.ID
	d.sceneID = &sceneID
	return appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, d)
}

// token is a token on this command's scene; anything else is a 404.
func (c *command) token() (db.DndVttSceneToken, error) {
	var tokenID uuid.UUID
	if present, err := c.f.decode("token_id", &tokenID, false); err != nil || !present {
		return db.DndVttSceneToken{}, firstErr(err, httpx.Unprocessable("token_id: field required"))
	}
	return c.tokenByID(tokenID)
}

func (c *command) tokenByID(tokenID uuid.UUID) (db.DndVttSceneToken, error) {
	t, err := c.q.Token(c.ctx, db.TokenParams{ID: tokenID, CampaignID: c.scene.CampaignID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && t.SceneID != c.scene.ID) {
		return db.DndVttSceneToken{}, httpx.NotFound("Token %s not found", tokenID)
	}
	if err == nil && !c.who.TokenVisible(tokenAccess(t), c.viewer.Editable) {
		return db.DndVttSceneToken{}, httpx.NotFound("Token %s not found", tokenID)
	}
	return t, err
}

func (c *command) record(id uuid.UUID) (TokenRecord, error) {
	row, err := c.q.SceneToken(c.ctx, db.SceneTokenParams{ID: id, CampaignID: c.scene.CampaignID})
	return tokenRecord(row), err
}

// ping is sent live and not saved: anyone on the scene sees it, nobody later.
func (h *TableRoutes) ping(w http.ResponseWriter, r *http.Request, campaignID, sceneID uuid.UUID, f fields) {
	ctx := r.Context()
	err := func() error {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return err
		}
		q := db.New(h.replica)
		who, err := require(ctx, q, campaignID, userID, access.ViewTable)
		if err != nil {
			return err
		}
		st, err := tableState(ctx, q, campaignID, userID)
		if err != nil {
			return err
		}
		if err := who.RequireScene(sceneID, current(db.LockTableStateRow(st))); err != nil {
			return err
		}
		if (&Viewer{Campaign: who, Curtain: st.Curtain, Lifted: st.CurtainLifted}).Curtained() {
			return httpx.Forbidden("the DM's curtain is down")
		}
		scene, err := liveScene(ctx, q, campaignID, sceneID)
		if err != nil {
			return err
		}
		c := &command{f: f, scene: scene}
		var x, y float64
		if err := c.position(0, true, &x, &y); err != nil {
			return err
		}
		if !h.pings.allow(userID, time.Now()) {
			return httpx.TooManyRequests("too many pings; wait a moment")
		}
		payload, _ := jsonMarshal(pingPayload{X: x, Y: y, UserID: userID})
		h.table.hub.PublishLive(ctx, Event{CampaignID: campaignID, SceneID: &sceneID, Type: Ping, Audience: AudienceAll,
			Payload: payload, ActorID: &userID, CreatedAt: time.Now().UTC()})
		return nil
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, seqResult{})
}
