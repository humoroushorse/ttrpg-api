package tabletop

import (
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Movement on a turn (docs/vtt/lld-dnd.md, "Actions and movement on a turn"). A move on the token's own turn in a
// fight counts against its speed: the path the drag drew, step by step (5-5-5, difficult terrain double), or the
// straight way without one. A player can't go past it but may ask the DMs (move.request), who allow it by making the
// move (token.move with request_id) or refuse it; a DM's own move past it is made with a warning. Each move is kept
// a day, for Undo of the caller's own last moves: this turn's in a fight, the last 15 minutes' outside one.

// Movement command and event types.
const (
	StandUp     = "stand.up"
	MoveRequest = "move.request"
	MoveRefuse  = "move.refuse"
	MoveUndo    = "move.undo"
	// DMs: a player asks to move past its speed
	MoveRequested = "move.requested"
	// to the player who asked, and the DMs
	MoveRefused = "move.refused"
)

// maxPathSteps is the longest path a move may carry.
const maxPathSteps = 2000

// undoWindow is how far back Undo reaches outside a fight.
const undoWindow = 15 * time.Minute

// ErrorPastSpeed is a refused move's code: the client offers to ask the DMs.
const ErrorPastSpeed = "PAST_SPEED"

var movementCommandFields = map[string][]string{
	StandUp:     {"character_id", "token_id"},
	MoveRequest: {"token_id", "x", "y", "path"},
	MoveRefuse:  {"request_id", "user_id", "token_id"},
	MoveUndo:    {},
}

type (
	moveRequestedPayload struct {
		RequestID uuid.UUID `json:"request_id"`
		TokenID   uuid.UUID `json:"token_id"`
		X         float64   `json:"x"`
		Y         float64   `json:"y"`
		Path      [][2]int  `json:"path,omitempty"`
		// what the move costs, and what it had left
		Feet   int32     `json:"feet"`
		Left   int32     `json:"left"`
		UserID uuid.UUID `json:"user_id"`
	}
	moveRefusedPayload struct {
		RequestID uuid.UUID `json:"request_id"`
		UserID    uuid.UUID `json:"user_id"`
		TokenID   uuid.UUID `json:"token_id"`
	}
)

// moveCost is what a move costs on its token's turn; i is -1 when it isn't counted (not its turn, no fight).
type moveCost struct {
	feet int32
	f    *fight
	i    int
}

// readPath reads a move's path: the footprint's top-left at each step, the start first. Nil when it has none.
func readPath(f fields) ([][2]int, error) {
	var path [][2]int
	present, err := f.decode("path", &path, false)
	if err != nil || !present {
		return nil, err
	}
	if len(path) < 2 || len(path) > maxPathSteps+1 {
		return nil, httpx.Unprocessable("path: 2 to %d squares, the start first", maxPathSteps+1)
	}
	for i := 1; i < len(path); i++ {
		dx, dy := path[i][0]-path[i-1][0], path[i][1]-path[i-1][1]
		if max(abs(dx), abs(dy)) != 1 {
			return nil, httpx.Unprocessable("path[%d]: each square next to the one before", i)
		}
	}
	return path, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// costOf counts a move's feet: on a square grid the path's steps (or the straight way), each onto difficult terrain
// twice; gridless, the line's length.
func (c *command) costOf(t db.DndVttSceneToken, x, y float64, path [][2]int) (int32, error) {
	distance := c.scene.GridDistance
	if c.scene.GridType != "square" {
		return int32(math.Round(math.Hypot(x-t.X, y-t.Y) * distance)), nil
	}
	from, to := [2]int{roundCell(t.X), roundCell(t.Y)}, [2]int{roundCell(x), roundCell(y)}
	if path == nil {
		return int32(math.Round(float64(max(abs(to[0]-from[0]), abs(to[1]-from[1]))) * distance)), nil
	}
	if path[0] != from || path[len(path)-1] != to {
		return 0, httpx.Unprocessable("path: from the token's square to where it goes")
	}
	difficult, err := c.difficultCells()
	if err != nil {
		return 0, err
	}
	size := max(int(math.Ceil(t.SizeCells)), 1)
	steps := 0
	for _, at := range path[1:] {
		steps++
		if onCells(difficult, at, size) {
			steps++
		}
	}
	return int32(math.Round(float64(steps) * distance)), nil
}

func roundCell(v float64) int { return int(math.Round(v)) }

// difficultCells are the squares of the scene's difficult terrain that's on.
func (c *command) difficultCells() (map[[2]int]bool, error) {
	areas, err := c.q.SceneAreas(c.ctx, db.SceneAreasParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID})
	if err != nil {
		return nil, err
	}
	out := map[[2]int]bool{}
	for _, a := range areas {
		if !a.Active || !a.Difficult {
			continue
		}
		var runs []CellRun
		if json.Unmarshal(a.Cells, &runs) != nil {
			continue
		}
		for _, run := range runs {
			for x := run[1]; x <= run[2]; x++ {
				out[[2]int{int(x), int(run[0])}] = true
			}
		}
	}
	return out, nil
}

// onCells: a footprint of size squares with its top-left at at covers one of cells.
func onCells(cells map[[2]int]bool, at [2]int, size int) bool {
	for dx := range size {
		for dy := range size {
			if cells[[2]int{at[0] + dx, at[1] + dy}] {
				return true
			}
		}
	}
	return false
}

// moveCost is what moving t to x, y costs its turn: counted when a fight on this scene has begun and it's t's turn.
func (c *command) moveCost(t db.DndVttSceneToken, x, y float64, path [][2]int) (moveCost, error) {
	feet, err := c.costOf(t, x, y, path)
	if err != nil {
		return moveCost{}, err
	}
	f, err := c.loadFight()
	if err != nil || f == nil || f.encounter.Round == 0 || f.encounter.TurnCombatantID == nil {
		return moveCost{feet: feet, f: f, i: -1}, err
	}
	i := f.ofToken(t.ID)
	if i < 0 || f.combatants[i].ID != *f.encounter.TurnCombatantID {
		return moveCost{feet: feet, f: f, i: -1}, nil
	}
	return moveCost{feet: feet, f: f, i: i}, nil
}

// allowMove refuses a player's move past its speed (the code says to ask the DMs), and warns of a DM's.
func (c *command) allowMove(cost moveCost) error {
	if cost.i < 0 {
		return nil
	}
	left := feetLeft(cost.f.combatants[cost.i])
	if left == nil || cost.feet <= *left {
		return nil
	}
	if !c.who.Can(access.RunFights) {
		e := httpx.Conflict("It has %s of movement left this turn, and that move is %s: ask the DM to go further",
			feetText(max(*left, 0)), feetText(cost.feet))
		e.Code = ErrorPastSpeed
		e.Issues = map[string]int32{"feet": cost.feet, "left": max(*left, 0)}
		return e
	}
	c.warnings = append(c.warnings, "Moved "+feetText(cost.feet-max(*left, 0))+" past its speed")
	return nil
}

// spendMove counts the move against its turn and keeps it for Undo: its encounter.updated when counted.
func (c *command) spendMove(t db.DndVttSceneToken, x, y float64, cost moveCost) ([]Event, error) {
	if c.batchID == uuid.Nil {
		c.batchID = uuid.New()
	}
	params := db.AddTokenMoveParams{CampaignID: t.CampaignID, SceneID: c.scene.ID, TokenID: t.ID, BatchID: c.batchID,
		FromX: t.X, FromY: t.Y, ToX: x, ToY: y, By: c.userID}
	if cost.f != nil && cost.f.encounter.Round > 0 {
		params.TurnSeq = cost.f.encounter.TurnSeq
	}
	var events []Event
	if cost.i >= 0 {
		cb := &cost.f.combatants[cost.i]
		params.Feet, params.CombatantID = cost.feet, &cb.ID
		cb.MovementUsed = min(cb.MovementUsed+cost.feet, maxFeet)
		if err := c.writeCombatant(cost.f, cost.i); err != nil {
			return nil, err
		}
		e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(cost.f, []uuid.UUID{cb.ID}, false))
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, c.q.AddTokenMove(c.ctx, params)
}

// requestMove is move.request (players): a move past the token's speed, sent to the DMs to allow or refuse.
func (c *command) requestMove() ([]Event, error) {
	t, err := c.token()
	if err != nil {
		return nil, err
	}
	if err := c.who.RequireMoveToken(tokenAccess(t), c.viewer.Editable); err != nil {
		return nil, err
	}
	x, y := t.X, t.Y
	if err := c.position(t.SizeCells, true, &x, &y); err != nil {
		return nil, err
	}
	path, err := readPath(c.f)
	if err != nil {
		return nil, err
	}
	cost, err := c.moveCost(t, x, y, path)
	if err != nil {
		return nil, err
	}
	var left *int32
	if cost.i >= 0 {
		left = feetLeft(cost.f.combatants[cost.i])
	}
	if left == nil || cost.feet <= *left {
		return nil, httpx.Unprocessable("it has the movement for that: move it")
	}
	e, err := c.event(draft{typ: MoveRequested, audience: AudienceDMs, payload: moveRequestedPayload{
		RequestID: uuid.New(), TokenID: t.ID, X: x, Y: y, Path: path, Feet: cost.feet, Left: max(*left, 0),
		UserID: c.userID}})
	return []Event{e}, err
}

// refuseMove is move.refuse (DMs): the player who asked is told no.
func (c *command) refuseMove() ([]Event, error) {
	if err := c.who.Require(access.RunFights); err != nil {
		return nil, err
	}
	var p moveRefusedPayload
	for _, part := range []struct {
		key string
		dst *uuid.UUID
	}{{"request_id", &p.RequestID}, {"user_id", &p.UserID}, {"token_id", &p.TokenID}} {
		if present, err := c.f.decode(part.key, part.dst, false); err != nil || !present {
			return nil, firstErr(err, httpx.Unprocessable("%s: field required", part.key))
		}
	}
	e, err := c.event(draft{typ: MoveRefused, audience: AudienceAll, payload: p})
	return []Event{e}, err
}

// moveRefusedFor: a refusal goes to the DMs and the player who asked.
func (v *Viewer) moveRefusedFor(e Event) bool {
	var p moveRefusedPayload
	return json.Unmarshal(e.Payload, &p) == nil && (v.DM() || p.UserID == v.UserID)
}

// undoMove is move.undo: the caller's last move (a group's together) goes back, with the movement it spent. Only
// this turn's in a fight, the last 15 minutes' outside one; refused once anyone moved one of its tokens since.
func (c *command) undoMove() ([]Event, error) {
	params := db.LastOwnMovesParams{CampaignID: c.scene.CampaignID, UserID: c.userID,
		Since: pgTime(time.Now().Add(-undoWindow))}
	f, err := c.loadFight()
	if err != nil {
		return nil, err
	}
	if f != nil && f.encounter.Round > 0 && f.encounter.TurnSeq != nil {
		params.Since, params.TurnSeq = pgTime(time.Now().Add(-24*time.Hour)), f.encounter.TurnSeq
	}
	rows, err := c.q.LastOwnMoves(c.ctx, params)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, httpx.Conflict("nothing of yours to undo this turn")
	}
	var events []Event
	for _, row := range rows {
		last, err := c.q.TokenLastMove(c.ctx, row.TokenID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && last.ID != row.ID) {
			return nil, httpx.Conflict("someone has moved it since: move it back by hand")
		}
		if err != nil {
			return nil, err
		}
		t, err := c.tokenByID(row.TokenID)
		if err != nil || t.SceneID != c.scene.ID {
			return nil, firstErr(err, httpx.Conflict("it's on another scene now"))
		}
		if err := c.who.RequireMoveToken(tokenAccess(t), c.viewer.Editable); err != nil {
			return nil, err
		}
		moved, err := c.moveTo(t, row.FromX, row.FromY)
		if err != nil {
			return nil, err
		}
		events = append(events, moved...)
		given, err := c.giveBackFeet(f, row)
		if err != nil {
			return nil, err
		}
		events = append(events, given...)
	}
	return events, c.q.UndoMoves(c.ctx, db.UndoMovesParams{BatchID: rows[0].BatchID, CampaignID: c.scene.CampaignID,
		By: c.userID})
}

// giveBackFeet returns an undone move's feet to its combatant, when it's still that turn.
func (c *command) giveBackFeet(f *fight, row db.DndVttTokenMove) ([]Event, error) {
	if row.Feet == 0 || row.CombatantID == nil || f == nil || !sameInt64(f.encounter.TurnSeq, row.TurnSeq) {
		return nil, nil
	}
	i := f.index(*row.CombatantID)
	if i < 0 {
		return nil, nil
	}
	cb := &f.combatants[i]
	cb.MovementUsed = max(cb.MovementUsed-row.Feet, 0)
	if err := c.writeCombatant(f, i); err != nil {
		return nil, err
	}
	e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, []uuid.UUID{cb.ID}, false))
	return []Event{e}, err
}

func pgTime(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func sameInt64(a, b *int64) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

// standUp is stand.up: Prone ends, for half its speed (rounded down) on its turn in a fight. A player can't with
// less movement left; a DM can, with a warning.
func (c *command) standUp() ([]Event, error) {
	t, err := c.target()
	if err != nil {
		return nil, err
	}
	if err := c.requireFull(t); err != nil {
		return nil, err
	}
	kept := make([]Effect, 0, len(t.state.Effects))
	for _, e := range t.state.Effects {
		if e.Condition != "prone" {
			kept = append(kept, e)
		}
	}
	if len(kept) == len(t.state.Effects) {
		return nil, httpx.Conflict("it isn't prone")
	}
	var events []Event
	f, i, err := c.fightCombatant(t)
	if err != nil {
		return nil, err
	}
	if i >= 0 && f.encounter.Round > 0 && f.encounter.TurnCombatantID != nil && *f.encounter.TurnCombatantID == f.combatants[i].ID {
		cb := &f.combatants[i]
		speed, err := c.speedOf(f.tokens[cb.TokenID])
		if err != nil {
			return nil, err
		}
		if speed != nil {
			cb.Speed = speed
			cost, left := *speed/2, *feetLeft(*cb)
			dm := c.who.Can(access.RunFights)
			switch {
			case *speed == 0 && !dm:
				return nil, httpx.Conflict("with a speed of 0 it can't stand up")
			case cost > left && !dm:
				e := httpx.Conflict("Standing up costs %s, and it has %s left", feetText(cost), feetText(max(left, 0)))
				e.Code = ErrorPastSpeed
				return nil, e
			case cost > left:
				c.warnings = append(c.warnings, "Stood up with "+feetText(max(left, 0))+" of movement left")
			}
			cb.MovementUsed = min(cb.MovementUsed+cost, maxFeet)
		} else {
			c.warnings = append(c.warnings, "Its speed isn't known: take half of it off by hand")
		}
		if err := c.writeCombatant(f, i); err != nil {
			return nil, err
		}
		e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, []uuid.UUID{cb.ID}, false))
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	after := t.state
	after.Effects = kept
	e, err := c.save(t, after)
	return append(events, e), err
}
