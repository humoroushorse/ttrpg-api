package tabletop

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Cast areas (docs/vtt/lld-dnd.md, "Spells tab and cast areas"): a spell area placed from a spell's own shape. It
// keeps the catalog spell, the token it was cast from and the shape as cast, so it can be edited as a cast, and one
// that follows its caster moves with that token. The cells are still worked out in the caster's browser (by its
// cover rules); the server only shifts them, so it needs no geometry.

// spellAreaShapes are the vtt schema's AreaOption shapes (the catalog's area_shapes).
var spellAreaShapes = []string{"sphere", "emanation", "cube", "cone", "line", "cylinder", "wall", "hemisphere",
	"square", "circle"}

// castShape is a cast's shape, in cells (origin, toward) and feet (sizes).
type castShape struct {
	Kind string `json:"kind"`
	// which of the spell's area options it is (Wall of Fire's wall or ring)
	Option int        `json:"option"`
	Origin [2]float64 `json:"origin"`
	// where a cone, line or wall points
	Toward    *[2]float64 `json:"toward,omitempty"`
	SizeFeet  float64     `json:"size_feet"`
	WidthFeet *float64    `json:"width_feet,omitempty"`
	// whom the spell leaves out (the caster; the creatures it chooses), so every viewer marks the same tokens
	Excludes []string `json:"excludes,omitempty"`
}

func readCastShape(raw json.RawMessage) (json.RawMessage, error) {
	if isNull(raw) {
		return nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var s castShape
	if err := decoder.Decode(&s); err != nil {
		return nil, httpx.Unprocessable("shape: %v", err)
	}
	if err := oneOf("shape.kind", s.Kind, spellAreaShapes...); err != nil {
		return nil, err
	}
	if s.Option < 0 || s.Option > 99 {
		return nil, httpx.Unprocessable("shape.option must be 0 to 99")
	}
	points := [][2]float64{s.Origin}
	if s.Toward != nil {
		points = append(points, *s.Toward)
	}
	for _, p := range points {
		if err := firstErr(finite("shape.origin", p[0], -1000, 1000), finite("shape.origin", p[1], -1000, 1000)); err != nil {
			return nil, err
		}
	}
	if err := finite("shape.size_feet", s.SizeFeet, 1e-6, 100_000); err != nil {
		return nil, err
	}
	for _, skip := range s.Excludes {
		if err := oneOf("shape.excludes", skip, "caster", "chosen_creatures"); err != nil {
			return nil, err
		}
	}
	if s.WidthFeet != nil {
		if err := finite("shape.width_feet", *s.WidthFeet, 1e-6, 100_000); err != nil {
			return nil, err
		}
	}
	return json.Marshal(s)
}

// castFields reads a spell area's own fields into base: its spell, its caster (a token, giving its character; or on
// adding, a character as before), its shape and whether it follows its caster. Other kinds may have none of them.
func (c *command) castFields(base AreaRecord, adding bool) (AreaRecord, error) {
	in, f := base, c.f
	keys := []string{"spell_name", "caster_token_id", "shape", "follows_caster", "caster_character_id", "spell_id"}
	if in.Kind != "spell" {
		for _, key := range keys {
			if f.has(key) {
				return in, httpx.Unprocessable("%s: only a spell area has one", key)
			}
		}
		return in, nil
	}
	if name, ok, err := f.text("spell_name", 200, adding, false); err != nil {
		return in, err
	} else if ok && name != nil {
		in.SpellName = name
	}
	if adding {
		if err := c.castSpell(&in); err != nil {
			return in, err
		}
	}
	if f.has("caster_token_id") {
		if err := c.castToken(&in); err != nil {
			return in, err
		}
	}
	if raw, ok := f["shape"]; ok {
		shape, err := readCastShape(raw)
		if err != nil {
			return in, err
		}
		in.Shape = shape
	}
	if _, err := f.decode("follows_caster", &in.FollowsCaster, false); err != nil {
		return in, err
	}
	if in.FollowsCaster && in.CasterTokenID == nil {
		return in, httpx.Unprocessable("follows_caster: needs caster_token_id, the token it follows")
	}
	return in, nil
}

// castSpell: on adding, the catalog spell (its name when none is given) and a caster named by character.
func (c *command) castSpell(in *AreaRecord) error {
	if _, err := c.f.decode("spell_id", &in.SpellID, true); err != nil {
		return err
	}
	if in.SpellID != nil {
		name, err := c.q.CatalogSpellName(c.ctx, *in.SpellID)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.Unprocessable("spell_id: no such spell in the catalog")
		}
		if err != nil {
			return err
		}
		if in.SpellName == nil {
			in.SpellName = &name
		}
	}
	if in.SpellName == nil {
		return httpx.Unprocessable("spell_name: a spell area needs one (or spell_id)")
	}
	if _, err := c.f.decode("caster_character_id", &in.CasterCharacterID, true); err != nil {
		return err
	}
	if in.CasterCharacterID != nil && !c.viewer.Known[*in.CasterCharacterID] {
		return httpx.Unprocessable("caster_character_id: not a character in this campaign")
	}
	return nil
}

// castToken: the token it's cast from, on this scene, and its character (a summon's, its controller); null: no caster.
func (c *command) castToken(in *AreaRecord) error {
	var tokenID *uuid.UUID
	if _, err := c.f.decode("caster_token_id", &tokenID, true); err != nil {
		return err
	}
	if tokenID != nil && c.f.has("caster_character_id") {
		return httpx.Unprocessable("caster_character_id, caster_token_id: one or the other; the token gives its character")
	}
	in.CasterTokenID, in.CasterCharacterID = tokenID, nil
	if tokenID == nil {
		in.FollowsCaster = false
		return nil
	}
	t, err := c.tokenByID(*tokenID)
	var answer *httpx.Error
	if errors.As(err, &answer) && answer.Status == http.StatusNotFound {
		return httpx.Unprocessable("caster_token_id: no such token on this scene")
	}
	if err != nil {
		return err
	}
	in.CasterCharacterID = t.CharacterID
	if in.CasterCharacterID == nil {
		in.CasterCharacterID = t.ControllerCharacterID
	}
	return nil
}

// updateAreaParams is in, an edit of row, as UpdateArea saves it.
func updateAreaParams(row db.DndVttSceneArea, in AreaRecord, cells []byte, count int, by uuid.UUID) db.UpdateAreaParams {
	return db.UpdateAreaParams{Name: in.Name, Description: in.Description, Active: in.Active, Shown: in.Shown,
		Difficult: in.Difficult, Cells: cells, CellCount: int32(count), SpellName: in.SpellName,
		CasterCharacterID: in.CasterCharacterID, CasterTokenID: in.CasterTokenID, Shape: in.Shape,
		FollowsCaster: in.FollowsCaster, By: by, ID: row.ID, CampaignID: row.CampaignID}
}

// followCaster moves the areas following a token by its step, from (x0, y0) to (x1, y1): their cells by whole cells
// (cut at the scene's edge) and their shape's points exactly. One area.updated each.
func (c *command) followCaster(tokenID uuid.UUID, x0, y0, x1, y1 float64) ([]Event, error) {
	if x0 == x1 && y0 == y1 {
		return nil, nil
	}
	rows, err := c.q.FollowingAreas(c.ctx, db.FollowingAreasParams{TokenID: tokenID, CampaignID: c.scene.CampaignID})
	if err != nil {
		return nil, err
	}
	const eps = 1e-6
	dx := int32(math.Floor(x1+eps)) - int32(math.Floor(x0+eps))
	dy := int32(math.Floor(y1+eps)) - int32(math.Floor(y0+eps))
	var events []Event
	for _, row := range rows {
		if row.SceneID != c.scene.ID {
			continue
		}
		before := areaRecord(row)
		cells, count, err := shiftRuns(before.Cells, dx, dy, c.scene.WidthCells, c.scene.HeightCells)
		if err != nil {
			// nothing of it left on the scene: it stays where it was
			continue
		}
		raw, err := json.Marshal(cells)
		if err != nil {
			return nil, err
		}
		moved, err := c.q.MoveArea(c.ctx, db.MoveAreaParams{Cells: raw, CellCount: int32(count),
			Shape: shiftShape(before.Shape, x1-x0, y1-y0), By: c.userID, ID: row.ID, CampaignID: row.CampaignID})
		if err != nil {
			return nil, err
		}
		was, wasActive := before.seenByPlayers(c.table), before.Active
		e, err := c.event(draft{typ: AreaUpdated, audience: AudienceAll,
			payload: areaPayload{Area: areaRecord(moved), WasSeen: &was, WasActive: &wasActive}})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// shiftRuns moves runs by whole cells, cutting what goes past the edge.
func shiftRuns(runs []CellRun, dx, dy, width, height int32) ([]CellRun, int, error) {
	shifted := make([]CellRun, 0, len(runs))
	for _, r := range runs {
		y, from, to := r[0]+dy, max(r[1]+dx, 0), min(r[2]+dx, width-1)
		if y < 0 || y >= height || from > to {
			continue
		}
		shifted = append(shifted, CellRun{y, from, to})
	}
	return normalizeRuns(shifted, width, height)
}

// shiftShape moves a cast's points by (dx, dy) cells; a shape it can't read is kept as it is.
func shiftShape(raw json.RawMessage, dx, dy float64) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var s castShape
	if json.Unmarshal(raw, &s) != nil {
		return raw
	}
	s.Origin = [2]float64{s.Origin[0] + dx, s.Origin[1] + dy}
	if s.Toward != nil {
		s.Toward = &[2]float64{s.Toward[0] + dx, s.Toward[1] + dy}
	}
	out, err := json.Marshal(s)
	if err != nil {
		return raw
	}
	return out
}
