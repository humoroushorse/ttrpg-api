package tabletop

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Saved markers (docs/vtt/lld-dnd.md, "Saved markers"): a marker set up once and placed again in any of the
// campaign's scenes, shared by its DMs. A placed one is a copy. The list loads when DM tools opens it, so changing it
// logs no table events; placing one is a command (saved_marker.place), as monster.place is.
const SavedMarkerPlace = "saved_marker.place"

var savedMarkerCommandFields = map[string][]string{
	SavedMarkerPlace: {"saved_marker_id", "x", "y", "count"},
}

var savedMarkerKeys = []string{"name", "player_name", "disposition", "player_disposition", "image_url", "size_cells",
	"layer", "seen_by", "monster_id", "hp_max", "armor_class", "sort_order"}

// SavedMarkerView is a saved marker as the API sends it (VttSavedMarker).
type SavedMarkerView struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// what players see instead: null the name, empty only its number
	PlayerName        *string    `json:"player_name"`
	Disposition       string     `json:"disposition"`
	PlayerDisposition *string    `json:"player_disposition"`
	ImageURL          *string    `json:"image_url"`
	SizeCells         float64    `json:"size_cells"`
	Layer             string     `json:"layer"`
	SeenBy            string     `json:"seen_by"`
	MonsterID         *uuid.UUID `json:"monster_id"`
	HpMax             *int32     `json:"hp_max"`
	ArmorClass        *int32     `json:"armor_class"`
	SortOrder         int32      `json:"sort_order"`
}

func savedMarkerView(row db.DndVttSavedMarker) SavedMarkerView {
	return SavedMarkerView{ID: row.ID, Name: row.Name, PlayerName: row.PlayerName, Disposition: row.Disposition,
		PlayerDisposition: row.PlayerDisposition, ImageURL: row.ImageUrl, SizeCells: row.SizeCells, Layer: row.Layer,
		SeenBy: row.SeenBy, MonsterID: row.MonsterID, HpMax: row.HpMax, ArmorClass: row.ArmorClass,
		SortOrder: row.SortOrder}
}

// savedMarkerInput merges a create or a change into base, checking each field as token.add does.
func savedMarkerInput(ctx context.Context, q *db.Queries, f fields, base SavedMarkerView) (SavedMarkerView, error) {
	in := base
	if name, ok, err := f.text("name", 200, false, false); err != nil {
		return in, err
	} else if ok {
		in.Name = *name
	}
	if in.Name == "" {
		return in, httpx.Unprocessable("name: field required")
	}
	if playerName, ok, err := f.text("player_name", 200, true, true); err != nil {
		return in, err
	} else if ok {
		in.PlayerName = playerName
	}
	if _, err := f.decode("disposition", &in.Disposition, false); err != nil {
		return in, err
	}
	if err := oneOf("disposition", in.Disposition, dispositions...); err != nil {
		return in, err
	}
	if _, err := f.decode("player_disposition", &in.PlayerDisposition, true); err != nil {
		return in, err
	}
	if in.PlayerDisposition != nil {
		if err := oneOf("player_disposition", *in.PlayerDisposition, dispositions...); err != nil {
			return in, err
		}
	}
	if image, ok, err := f.text("image_url", 2048, true, false); err != nil {
		return in, err
	} else if ok {
		in.ImageURL = image
	}
	if in.ImageURL != nil {
		if err := imageURL("image_url", *in.ImageURL); err != nil {
			return in, err
		}
	}
	if _, err := f.decode("size_cells", &in.SizeCells, false); err != nil {
		return in, err
	}
	if err := finite("size_cells", in.SizeCells, 0.25, 50); err != nil {
		return in, err
	}
	if _, err := f.decode("layer", &in.Layer, false); err != nil {
		return in, err
	}
	if err := oneOf("layer", in.Layer, access.LayerTokens, access.LayerDM); err != nil {
		return in, err
	}
	if _, err := f.decode("seen_by", &in.SeenBy, false); err != nil {
		return in, err
	}
	if err := oneOf("seen_by", in.SeenBy, "everyone", "players_of_it"); err != nil {
		return in, err
	}
	if _, err := f.decode("monster_id", &in.MonsterID, true); err != nil {
		return in, err
	}
	if in.MonsterID != nil && (base.MonsterID == nil || *base.MonsterID != *in.MonsterID) {
		known, err := q.MonsterExists(ctx, *in.MonsterID)
		if err != nil {
			return in, err
		}
		if !known {
			return in, httpx.Unprocessable("monster_id: monster %s not found", *in.MonsterID)
		}
	}
	for _, number := range []struct {
		key      string
		dst      **int32
		min, max float64
	}{{"hp_max", &in.HpMax, 1, 10_000}, {"armor_class", &in.ArmorClass, 0, 50}} {
		if _, err := f.decode(number.key, number.dst, true); err != nil {
			return in, err
		}
		if *number.dst != nil {
			if err := finite(number.key, float64(**number.dst), number.min, number.max); err != nil {
				return in, err
			}
		}
	}
	if _, err := f.decode("sort_order", &in.SortOrder, false); err != nil {
		return in, err
	}
	return in, nil
}

// ListVttSavedMarkers is GET /vtt/campaigns/{entity_id}/saved-markers: the campaign's, in the DMs' order (DMs).
func (h *TableRoutes) ListVttSavedMarkers(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	out, err := func() ([]SavedMarkerView, error) {
		q, _, err := h.savedMarkerAccess(ctx, id)
		if err != nil {
			return nil, err
		}
		rows, err := q.SavedMarkers(ctx, id)
		if err != nil {
			return nil, err
		}
		out := make([]SavedMarkerView, len(rows))
		for i, row := range rows {
			out[i] = savedMarkerView(row)
		}
		return out, nil
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"entities": out})
}

// CreateVttSavedMarker is POST /vtt/campaigns/{entity_id}/saved-markers (DMs): last in the list.
func (h *TableRoutes) CreateVttSavedMarker(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	f, err := readFields(r, savedMarkerKeys...)
	if err != nil {
		writeError(w, r, err)
		return
	}
	out, err := func() (SavedMarkerView, error) {
		q, userID, err := h.savedMarkerAccess(ctx, id)
		if err != nil {
			return SavedMarkerView{}, err
		}
		in, err := savedMarkerInput(ctx, q, f, SavedMarkerView{Disposition: "hostile", SizeCells: 1,
			Layer: access.LayerTokens, SeenBy: "everyone"})
		if err != nil {
			return SavedMarkerView{}, err
		}
		row, err := q.AddSavedMarker(ctx, db.AddSavedMarkerParams{CampaignID: id, Name: in.Name, PlayerName: in.PlayerName,
			Disposition: in.Disposition, PlayerDisposition: in.PlayerDisposition, ImageUrl: in.ImageURL,
			SizeCells: in.SizeCells, Layer: in.Layer, SeenBy: in.SeenBy, MonsterID: in.MonsterID, HpMax: in.HpMax,
			ArmorClass: in.ArmorClass, By: userID})
		return savedMarkerView(row), err
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, out)
}

// UpdateVttSavedMarker is PATCH /vtt/saved-markers/{entity_id} (DMs): only what's sent changes; null clears an
// optional field.
func (h *TableRoutes) UpdateVttSavedMarker(w http.ResponseWriter, r *http.Request, markerID api.EntityId) {
	ctx := r.Context()
	f, err := readFields(r, savedMarkerKeys...)
	if err != nil {
		writeError(w, r, err)
		return
	}
	out, err := func() (SavedMarkerView, error) {
		q, userID, row, err := h.savedMarkerOf(ctx, markerID)
		if err != nil {
			return SavedMarkerView{}, err
		}
		in, err := savedMarkerInput(ctx, q, f, savedMarkerView(row))
		if err != nil {
			return SavedMarkerView{}, err
		}
		updated, err := q.UpdateSavedMarker(ctx, db.UpdateSavedMarkerParams{Name: in.Name, PlayerName: in.PlayerName,
			Disposition: in.Disposition, PlayerDisposition: in.PlayerDisposition, ImageUrl: in.ImageURL,
			SizeCells: in.SizeCells, Layer: in.Layer, SeenBy: in.SeenBy, MonsterID: in.MonsterID, HpMax: in.HpMax,
			ArmorClass: in.ArmorClass, SortOrder: in.SortOrder, By: userID, ID: row.ID, CampaignID: row.CampaignID})
		return savedMarkerView(updated), err
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// DeleteVttSavedMarker is DELETE /vtt/saved-markers/{entity_id} (DMs). The markers placed from it stay.
func (h *TableRoutes) DeleteVttSavedMarker(w http.ResponseWriter, r *http.Request, markerID api.EntityId) {
	ctx := r.Context()
	err := func() error {
		q, _, row, err := h.savedMarkerOf(ctx, markerID)
		if err != nil {
			return err
		}
		return q.RemoveSavedMarker(ctx, db.RemoveSavedMarkerParams{ID: row.ID, CampaignID: row.CampaignID})
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// savedMarkerAccess: the caller may manage the campaign's saved markers (its DMs).
func (h *TableRoutes) savedMarkerAccess(ctx context.Context, campaignID uuid.UUID) (*db.Queries, uuid.UUID, error) {
	userID, err := h.users.CurrentUserID(ctx)
	if err != nil {
		return nil, uuid.Nil, err
	}
	q := db.New(h.master)
	_, err = require(ctx, q, campaignID, userID, access.PlaceTokens)
	return q, userID, err
}

// savedMarkerOf is the saved marker, for one of its campaign's DMs; anyone else gets a 404 that names no campaign.
func (h *TableRoutes) savedMarkerOf(ctx context.Context, markerID uuid.UUID) (*db.Queries, uuid.UUID, db.DndVttSavedMarker, error) {
	notFound := httpx.NotFound("Saved marker %s not found", markerID)
	campaignID, err := db.New(h.master).SavedMarkerCampaign(ctx, markerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, uuid.Nil, db.DndVttSavedMarker{}, notFound
	}
	if err != nil {
		return nil, uuid.Nil, db.DndVttSavedMarker{}, err
	}
	q, userID, err := h.savedMarkerAccess(ctx, campaignID)
	var e *httpx.Error
	if errors.As(err, &e) && (e.Status == http.StatusNotFound || e.Status == http.StatusForbidden) {
		return nil, uuid.Nil, db.DndVttSavedMarker{}, notFound
	}
	if err != nil {
		return nil, uuid.Nil, db.DndVttSavedMarker{}, err
	}
	row, err := q.SavedMarker(ctx, db.SavedMarkerParams{ID: markerID, CampaignID: campaignID})
	return q, userID, row, err
}

// placeSaved is saved_marker.place: count copies of a saved marker (1 to 20), the first at x, y and the rest in
// the nearest free cells, as monster.place does. A hostile one is numbered (Goblin #1 to #4) and, where the scene
// reveals only numbers, shown to players by its number alone. Its hit points start full.
func (c *command) placeSaved() ([]Event, error) {
	if err := c.who.Require(access.PlaceTokens); err != nil {
		return nil, err
	}
	var markerID uuid.UUID
	if present, err := c.f.decode("saved_marker_id", &markerID, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("saved_marker_id: field required"))
	}
	saved, err := c.q.SavedMarker(c.ctx, db.SavedMarkerParams{ID: markerID, CampaignID: c.scene.CampaignID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.Unprocessable("saved_marker_id: saved marker %s not found", markerID)
	}
	if err != nil {
		return nil, err
	}
	count := 1
	if _, err := c.f.decode("count", &count, false); err != nil {
		return nil, err
	}
	if count < 1 || count > maxMonstersPlaced {
		return nil, httpx.Unprocessable("count must be 1 to %d", maxMonstersPlaced)
	}
	var x, y float64
	if err := c.position(saved.SizeCells, true, &x, &y); err != nil {
		return nil, err
	}
	spots, err := c.monsterSpots(x, y, saved.SizeCells, count)
	if err != nil {
		return nil, err
	}
	hostile := saved.Disposition == "hostile"
	playerName := saved.PlayerName
	if hostile && playerName == nil && parseSettings(c.scene.Settings).TokenReveal == "numbers" {
		empty := "" // players see only the number
		playerName = &empty
	}
	events := make([]Event, 0, count)
	for _, spot := range spots {
		var number *int32
		if hostile {
			n, err := c.q.NextTokenNumber(c.ctx, db.NextTokenNumberParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID})
			if err != nil {
				return nil, err
			}
			number = &n
		}
		row, err := c.q.AddToken(c.ctx, db.AddTokenParams{CampaignID: c.scene.CampaignID, SceneID: c.scene.ID,
			Kind: "marker", Name: &saved.Name, PlayerName: playerName, Number: number, Disposition: saved.Disposition,
			PlayerDisposition: saved.PlayerDisposition, ImageUrl: saved.ImageUrl, X: spot[0], Y: spot[1],
			SizeCells: saved.SizeCells, Layer: saved.Layer, MonsterID: saved.MonsterID, HpCurrent: saved.HpMax,
			HpMax: saved.HpMax, ArmorClass: saved.ArmorClass, SeenBy: &saved.SeenBy, By: c.userID})
		if err != nil {
			return nil, err
		}
		rec, err := c.record(row.ID)
		if err != nil {
			return nil, err
		}
		if view, ok := c.viewer.Token(rec); ok {
			c.placed = append(c.placed, view)
		}
		e, err := c.event(draft{typ: TokenAdded, audience: tokenAudience(accessToken(rec)), payload: tokenPayload{Token: rec}})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}
