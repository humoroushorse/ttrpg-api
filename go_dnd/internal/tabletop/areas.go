package tabletop

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Areas (docs/vtt/lld-dnd.md, "Areas"): a named set of cells on a scene (difficult terrain, a trap, anything the DM
// names). Players see one only while it's on and shown to them.

const (
	AreaAdd    = "area.add"
	AreaUpdate = "area.update"
	AreaRemove = "area.remove"

	AreaAdded   = "area.added"
	AreaUpdated = "area.updated"
	AreaRemoved = "area.removed"
)

// maxAreaCells is the most cells one area takes.
const maxAreaCells = 10_000

var areaKinds = []string{"arrival", "difficult_terrain", "trap", "spell", "other"}

var areaCommandFields = map[string][]string{
	AreaAdd: {"area_kind", "name", "description", "active", "shown", "difficult", "cells", "caster_character_id",
		"spell_name", "spell_id", "caster_token_id", "shape", "follows_caster"},
	AreaUpdate: {"area_id", "name", "description", "active", "shown", "difficult", "cells", "spell_name",
		"caster_token_id", "shape", "follows_caster"},
	AreaRemove: {"area_id"},
}

// CellRun is a row's cells from one column to another, both included: [y, x_from, x_to].
type CellRun [3]int32

// AreaRecord is an area as events and the state carry it (VttArea).
type AreaRecord struct {
	ID      uuid.UUID `json:"id"`
	SceneID uuid.UUID `json:"scene_id"`
	Kind    string    `json:"kind"`
	Name    string    `json:"name"`
	// null: the kind's own
	Description *string   `json:"description"`
	Active      bool      `json:"active"`
	Shown       bool      `json:"shown"`
	Difficult   bool      `json:"difficult"`
	Cells       []CellRun `json:"cells"`
	// a spell area's: who cast it (the character, from the token when cast from one), and what
	CasterCharacterID *uuid.UUID `json:"caster_character_id,omitempty"`
	SpellName         *string    `json:"spell_name,omitempty"`
	// a cast's (casts.go): the catalog spell, the token it was cast from, the shape as cast, and whether it moves
	// with that token
	SpellID       *uuid.UUID      `json:"spell_id,omitempty"`
	CasterTokenID *uuid.UUID      `json:"caster_token_id,omitempty"`
	Shape         json.RawMessage `json:"shape,omitempty"`
	FollowsCaster bool            `json:"follows_caster,omitempty"`
	// who drew it: a player's freeform spell area is theirs
	CreatedBy *uuid.UUID `json:"created_by,omitempty"`
	// a cast from a character's spells (active_spells.go): it ends with that active spell
	ActiveSpellID *uuid.UUID `json:"active_spell_id,omitempty"`
	// an instantaneous spell's shape, gone when the fight's turn moves on
	EndsWithTurn bool `json:"ends_with_turn,omitempty"`
}

func areaRecord(a db.DndVttSceneArea) AreaRecord {
	var cells []CellRun
	_ = json.Unmarshal(a.Cells, &cells)
	return AreaRecord{ID: a.ID, SceneID: a.SceneID, Kind: a.Kind, Name: a.Name, Description: a.Description,
		Active: a.Active, Shown: a.Shown, Difficult: a.Difficult, Cells: cells, CasterCharacterID: a.CasterCharacterID,
		SpellName: a.SpellName, SpellID: a.SpellID, CasterTokenID: a.CasterTokenID, Shape: a.Shape,
		FollowsCaster: a.FollowsCaster, CreatedBy: &a.CreatedBy, ActiveSpellID: a.ActiveSpellID,
		EndsWithTurn: a.EndsWithTurn}
}

// seenByPlayers: on, and shown to them. The arrival zone is shown while the table lets players place their own
// characters, which go in it.
func (a AreaRecord) seenByPlayers(table TableSettings) bool {
	return a.Active && (a.Shown || (a.Kind == "arrival" && table.Arrival == ArrivalPlayers))
}

// casts: a spell area of a character v plays, or one they drew with no caster, which they always see while it's on.
func (v *Viewer) casts(a AreaRecord) bool {
	if a.Kind != "spell" {
		return false
	}
	if a.CasterCharacterID != nil {
		return v.Editable[*a.CasterCharacterID]
	}
	return a.CasterTokenID == nil && a.CreatedBy != nil && *a.CreatedBy == v.UserID
}

// Area is the area as v may see it; false when they may not know it's there.
func (v *Viewer) Area(a AreaRecord) (AreaRecord, bool) {
	return a, v.DM() || a.seenByPlayers(v.Table) || (a.Active && v.casts(a))
}

type (
	areaPayload struct {
		Area AreaRecord `json:"area"`
		// area.updated: whether players saw it before (and whether it was on, for its caster's player), so those who
		// no longer do are told it went
		WasSeen   *bool `json:"was_seen,omitempty"`
		WasActive *bool `json:"was_active,omitempty"`
	}
	areaRemovedPayload struct {
		AreaID    uuid.UUID `json:"area_id"`
		WasSeen   bool      `json:"was_seen"`
		WasActive bool      `json:"was_active"`
		// a spell area's caster, whose players saw it, or the player who drew it with none
		CasterCharacterID *uuid.UUID `json:"caster_character_id,omitempty"`
		CasterTokenID     *uuid.UUID `json:"caster_token_id,omitempty"`
		CreatedBy         *uuid.UUID `json:"created_by,omitempty"`
	}
)

// normalizeRuns sorts and merges runs, keeping them on a scene of width × height: what's stored, and what makes
// the same cells compare equal however they were drawn.
func normalizeRuns(runs []CellRun, width, height int32) ([]CellRun, int, error) {
	if len(runs) == 0 {
		return nil, 0, httpx.Unprocessable("cells: at least one")
	}
	for i, r := range runs {
		if r[0] < 0 || r[0] >= height || r[1] < 0 || r[1] > r[2] || r[2] >= width {
			return nil, 0, httpx.Unprocessable("cells[%d]: [y, x_from, x_to] on the scene, x_from no more than x_to", i)
		}
	}
	sorted := slices.Clone(runs)
	slices.SortFunc(sorted, func(a, b CellRun) int {
		if a[0] != b[0] {
			return int(a[0] - b[0])
		}
		return int(a[1] - b[1])
	})
	out := []CellRun{sorted[0]}
	for _, r := range sorted[1:] {
		last := &out[len(out)-1]
		if r[0] == last[0] && r[1] <= last[2]+1 {
			last[2] = max(last[2], r[2])
			continue
		}
		out = append(out, r)
	}
	count := 0
	for _, r := range out {
		count += int(r[2] - r[1] + 1)
	}
	if count > maxAreaCells {
		return nil, 0, httpx.Unprocessable("cells: at most %d", maxAreaCells)
	}
	return out, count, nil
}

// areaFields reads what area.add and area.update share into base.
func (c *command) areaFields(base AreaRecord) (AreaRecord, int, error) {
	in, f := base, c.f
	if name, ok, err := f.text("name", 200, false, false); err != nil {
		return in, 0, err
	} else if ok {
		in.Name = *name
	}
	if in.Name == "" {
		return in, 0, httpx.Unprocessable("name: field required")
	}
	if description, ok, err := f.text("description", 1000, true, false); err != nil {
		return in, 0, err
	} else if ok {
		in.Description = description
	}
	for _, flag := range []struct {
		key string
		dst *bool
	}{{"active", &in.Active}, {"shown", &in.Shown}, {"difficult", &in.Difficult}} {
		if _, err := f.decode(flag.key, flag.dst, false); err != nil {
			return in, 0, err
		}
	}
	var runs []CellRun
	present, err := f.decode("cells", &runs, false)
	if err != nil {
		return in, 0, err
	}
	if !present && in.Cells == nil {
		return in, 0, httpx.Unprocessable("cells: field required")
	}
	if present {
		in.Cells = runs
	}
	cells, count, err := normalizeRuns(in.Cells, c.scene.WidthCells, c.scene.HeightCells)
	in.Cells = cells
	return in, count, err
}

// mayDraw: DMs draw any area; players a spell area of a character they play, or one with no caster that they drew
// (a new one is theirs), adding one only when the table lets them.
func (c *command) mayDraw(a AreaRecord, adding bool) error {
	if c.who.Can(access.ManageScenes) {
		return nil
	}
	ours := a.Kind == "spell" && c.viewer.casts(a)
	if adding && a.Kind == "spell" && a.CasterCharacterID == nil && a.CasterTokenID == nil {
		ours = true
	}
	if !ours {
		return c.who.Require(access.ManageScenes)
	}
	if adding && c.table.SpellAreas != SpellAreasPlayers {
		return httpx.Forbidden("the table doesn't let players draw spell areas")
	}
	return nil
}

func (c *command) addArea() (Event, error) {
	var kind string
	if present, err := c.f.decode("area_kind", &kind, false); err != nil || !present {
		return Event{}, firstErr(err, httpx.Unprocessable("area_kind: field required"))
	}
	if err := oneOf("area_kind", kind, areaKinds...); err != nil {
		return Event{}, err
	}
	// a trap drawn in play mustn't give itself away
	// the arrival zone's players see it when the table says (seenByPlayers)
	shown := kind != "trap" && kind != "arrival"
	base, err := c.castFields(AreaRecord{Kind: kind, Active: true, Shown: shown, Difficult: kind == "difficult_terrain"}, true)
	if err != nil {
		return Event{}, err
	}
	if err := c.mayDraw(base, true); err != nil {
		return Event{}, err
	}
	in, count, err := c.areaFields(base)
	if err != nil {
		return Event{}, err
	}
	cells, err := json.Marshal(in.Cells)
	if err != nil {
		return Event{}, err
	}
	row, err := c.q.AddArea(c.ctx, db.AddAreaParams{CampaignID: c.scene.CampaignID, SceneID: c.scene.ID, Kind: kind,
		Name: in.Name, Description: in.Description, Active: in.Active, Shown: in.Shown, Difficult: in.Difficult,
		Cells: cells, CellCount: int32(count), CasterCharacterID: in.CasterCharacterID, SpellName: in.SpellName,
		SpellID: in.SpellID, CasterTokenID: in.CasterTokenID, Shape: in.Shape, FollowsCaster: in.FollowsCaster,
		ActiveSpellID: c.areaOfSpell, EndsWithTurn: c.areaEndsWithTurn, By: c.userID})
	if err != nil {
		return Event{}, err
	}
	return c.event(draft{typ: AreaAdded, audience: AudienceAll, payload: areaPayload{Area: areaRecord(row)}})
}

// area is an area on this command's scene; anything else is a 404.
func (c *command) area() (db.DndVttSceneArea, error) {
	var id uuid.UUID
	if present, err := c.f.decode("area_id", &id, false); err != nil || !present {
		return db.DndVttSceneArea{}, firstErr(err, httpx.Unprocessable("area_id: field required"))
	}
	a, err := c.q.SceneArea(c.ctx, db.SceneAreaParams{ID: id, CampaignID: c.scene.CampaignID})
	if err != nil || a.SceneID != c.scene.ID {
		return db.DndVttSceneArea{}, httpx.NotFound("Area %s not found", id)
	}
	return a, nil
}

func (c *command) updateArea() (Event, error) {
	row, err := c.area()
	if err != nil {
		return Event{}, err
	}
	before := areaRecord(row)
	if err := c.mayDraw(before, false); err != nil {
		return Event{}, err
	}
	changed, err := c.castFields(before, false)
	if err != nil {
		return Event{}, err
	}
	// a new caster must be one they play too
	if err := c.mayDraw(changed, false); err != nil {
		return Event{}, err
	}
	in, count, err := c.areaFields(changed)
	if err != nil {
		return Event{}, err
	}
	cells, err := json.Marshal(in.Cells)
	if err != nil {
		return Event{}, err
	}
	row, err = c.q.UpdateArea(c.ctx, updateAreaParams(row, in, cells, count, c.userID))
	if err != nil {
		return Event{}, err
	}
	was, wasActive := before.seenByPlayers(c.table), before.Active
	return c.event(draft{typ: AreaUpdated, audience: AudienceAll,
		payload: areaPayload{Area: areaRecord(row), WasSeen: &was, WasActive: &wasActive}})
}

func (c *command) removeArea() (Event, error) {
	row, err := c.area()
	if err != nil {
		return Event{}, err
	}
	gone := areaRecord(row)
	if err := c.mayDraw(gone, false); err != nil {
		return Event{}, err
	}
	return c.dropArea(row)
}

// dropArea removes an area of this command's scene, whoever may: area.remove's checks are done, or it ends with
// its active spell.
func (c *command) dropArea(row db.DndVttSceneArea) (Event, error) {
	gone := areaRecord(row)
	if err := c.q.RemoveArea(c.ctx, db.RemoveAreaParams{ID: row.ID, CampaignID: row.CampaignID}); err != nil {
		return Event{}, err
	}
	return c.event(draft{typ: AreaRemoved, audience: AudienceAll, payload: areaRemovedPayload{AreaID: row.ID,
		WasSeen: gone.seenByPlayers(c.table), WasActive: gone.Active, CasterCharacterID: gone.CasterCharacterID,
		CasterTokenID: gone.CasterTokenID, CreatedBy: gone.CreatedBy}})
}

// clipAreas cuts the scene's areas to a new width × height, before the scene is saved at that size: the cells past
// the edge go, and each area changed is logged. An area that would have no cells left refuses the resize instead,
// naming it, so the DM moves or deletes it first rather than losing it.
func clipAreas(ctx context.Context, q *db.Queries, scene db.DndVttScene, width, height int32, table TableSettings,
	by uuid.UUID) ([]Event, error) {
	if width >= scene.WidthCells && height >= scene.HeightCells {
		return nil, nil
	}
	rows, err := q.SceneAreas(ctx, db.SceneAreasParams{SceneID: scene.ID, CampaignID: scene.CampaignID})
	if err != nil {
		return nil, err
	}
	type cut struct {
		row   db.DndVttSceneArea
		cells []CellRun
		count int
	}
	var cuts []cut
	var lost []string
	for _, row := range rows {
		before := areaRecord(row)
		var cells []CellRun
		count := 0
		for _, run := range before.Cells {
			if run[0] >= height || run[1] >= width {
				continue
			}
			kept := CellRun{run[0], run[1], min(run[2], width-1)}
			cells = append(cells, kept)
			count += int(kept[2] - kept[1] + 1)
		}
		switch {
		case len(cells) == 0:
			lost = append(lost, before.Name)
		case len(cells) != len(before.Cells) || !slices.Equal(cells, before.Cells):
			cuts = append(cuts, cut{row: row, cells: cells, count: count})
		}
	}
	if len(lost) > 0 {
		return nil, httpx.Conflict("%s would be off the smaller scene: move or delete them first", strings.Join(lost, ", "))
	}
	events := make([]Event, 0, len(cuts))
	for _, c := range cuts {
		cells, err := json.Marshal(c.cells)
		if err != nil {
			return nil, err
		}
		before := areaRecord(c.row)
		row, err := q.UpdateArea(ctx, updateAreaParams(c.row, before, cells, c.count, by))
		if err != nil {
			return nil, err
		}
		was, wasActive := before.seenByPlayers(table), before.Active
		sceneID := scene.ID
		e, err := appendEvent(ctx, q, scene.CampaignID, by, nil, draft{typ: AreaUpdated, audience: AudienceAll,
			sceneID: &sceneID, payload: areaPayload{Area: areaRecord(row), WasSeen: &was, WasActive: &wasActive}})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// areaEvent is an area event as v may see it: players are told of an area when it comes into their view and when
// it leaves it, as they are of a token.
func (v *Viewer) areaEvent(e Event) (string, any, bool) {
	if e.Type == AreaRemoved {
		var p areaRemovedPayload
		if json.Unmarshal(e.Payload, &p) != nil {
			return "", nil, false
		}
		theirs := p.WasActive && v.casts(AreaRecord{Kind: "spell", CasterCharacterID: p.CasterCharacterID,
			CasterTokenID: p.CasterTokenID, CreatedBy: p.CreatedBy})
		if !v.DM() && !p.WasSeen && !theirs {
			return "", nil, false
		}
		return e.Type, map[string]any{"area_id": p.AreaID}, true
	}
	var p areaPayload
	if json.Unmarshal(e.Payload, &p) != nil {
		return "", nil, false
	}
	area, seen := v.Area(p.Area)
	wasSeen := v.DM() || (p.WasSeen != nil && *p.WasSeen) || (p.WasActive != nil && *p.WasActive && v.casts(p.Area))
	switch {
	case e.Type == AreaAdded && seen:
		return e.Type, areaPayload{Area: area}, true
	case seen && wasSeen:
		return AreaUpdated, areaPayload{Area: area}, true
	case seen:
		return AreaAdded, areaPayload{Area: area}, true
	case wasSeen && e.Type == AreaUpdated:
		return AreaRemoved, map[string]any{"area_id": p.Area.ID}, true
	}
	return "", nil, false
}

// AreaEntered: a token moved into a trap hidden from players (DMs only; payload {area_id, token_id}).
const AreaEntered = "area.entered"

type areaEnteredPayload struct {
	AreaID  uuid.UUID `json:"area_id"`
	TokenID uuid.UUID `json:"token_id"`
}

// footprint: the whole cells a token at (x, y), size cells across, covers.
func footprint(x, y, size float64) [][2]int32 {
	const eps = 1e-6
	var cells [][2]int32
	for cy := int32(math.Floor(y + eps)); float64(cy) < y+size-eps; cy++ {
		for cx := int32(math.Floor(x + eps)); float64(cx) < x+size-eps; cx++ {
			cells = append(cells, [2]int32{cx, cy})
		}
	}
	return cells
}

func covers(runs []CellRun, cells [][2]int32) bool {
	for _, cell := range cells {
		for _, r := range runs {
			if r[0] == cell[1] && cell[0] >= r[1] && cell[0] <= r[2] {
				return true
			}
		}
	}
	return false
}

// trapsEntered: area.entered for each trap hidden from players that the token covers now and didn't before
// (before nil: it was just placed).
func (c *command) trapsEntered(tokenID uuid.UUID, before *[3]float64, x, y, size float64) ([]Event, error) {
	rows, err := c.q.SceneAreas(c.ctx, db.SceneAreasParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID})
	if err != nil {
		return nil, err
	}
	now := footprint(x, y, size)
	var was [][2]int32
	if before != nil {
		was = footprint(before[0], before[1], before[2])
	}
	var events []Event
	for _, row := range rows {
		if row.Kind != "trap" || !row.Active || row.Shown {
			continue
		}
		cells := areaRecord(row).Cells
		if !covers(cells, now) || covers(cells, was) {
			continue
		}
		e, err := c.event(draft{typ: AreaEntered, audience: AudienceDMs, payload: areaEnteredPayload{AreaID: row.ID, TokenID: tokenID}})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// arrivalZone is the scene's arrival zone's cells while it's on; nil: none (around the scene's middle, and
// anywhere for players).
func arrivalZone(ctx context.Context, q *db.Queries, scene db.DndVttScene) ([]CellRun, error) {
	row, err := q.ArrivalArea(ctx, db.ArrivalAreaParams{SceneID: scene.ID, CampaignID: scene.CampaignID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return areaRecord(row).Cells, nil
}
