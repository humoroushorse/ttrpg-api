package tabletop

import (
	"encoding/json"
	"net/http"

	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// How characters get onto a scene.
const (
	// the DM places them (DM tools, drag and drop, "Place the party")
	ArrivalDM = "dm"
	// a player's characters are placed in the scene's arrival zone when they arrive (the scene is shown
	// to everyone, or the DM moves them there), if they have no token on it yet
	ArrivalAuto = "auto"
	// players place their own characters' tokens, in the arrival zone when the scene has one
	ArrivalPlayers = "players"
)

// Who places summons and familiars.
const (
	SummonsDMs     = "dms"
	SummonsPlayers = "players"
)

// Who draws spell areas (docs/vtt/lld-dnd.md, "The spell layer"): the DMs, or players too, for a character they
// play.
const (
	SpellAreasDMs     = "dms"
	SpellAreasPlayers = "players"
)

// Who may cast a spell without spending a slot (a scroll, an item, the DM's say-so): players too, or the DMs only.
const (
	CastWithoutSlotPlayers = "players"
	CastWithoutSlotDMs     = "dms"
)

// Who brings a dead character back (health.revive): the DMs, or its players too.
const (
	ReviveDMs     = "dms"
	RevivePlayers = "players"
)

// What players see of a marker's hit points (the DMs and a summon's controller see the numbers).
const (
	// healthy, wounded, bloodied, down
	MarkerHealthCue = "cue"
	// a locked bar: they know it has hit points, not how many are left
	MarkerHealthHidden = "hidden"
)

// TableSettings are the table's settings (dnd_vtt.campaign_state.settings), with defaults filled in.
type TableSettings struct {
	Arrival string `json:"arrival"`
	Summons string `json:"summons"`
	// how many markers one character may control on a scene, when players place them
	SummonsPerCharacter int    `json:"summons_per_character"`
	MarkerHealth        string `json:"marker_health"`
	SpellAreas          string `json:"spell_areas"`
	CastWithoutSlot     string `json:"cast_without_slot"`
	Revive              string `json:"revive"`
}

const maxSummonsPerCharacter = 20

func defaultTableSettings() TableSettings {
	return TableSettings{Arrival: ArrivalDM, Summons: SummonsDMs, SummonsPerCharacter: 8, MarkerHealth: MarkerHealthCue,
		SpellAreas: SpellAreasDMs, CastWithoutSlot: CastWithoutSlotPlayers, Revive: ReviveDMs}
}

// parseTableSettings reads stored settings; a missing or unknown value is its default.
func parseTableSettings(raw []byte) TableSettings {
	out := defaultTableSettings()
	var stored struct {
		Arrival             *string `json:"arrival"`
		Summons             *string `json:"summons"`
		SummonsPerCharacter *int    `json:"summons_per_character"`
		MarkerHealth        *string `json:"marker_health"`
		SpellAreas          *string `json:"spell_areas"`
		CastWithoutSlot     *string `json:"cast_without_slot"`
		Revive              *string `json:"revive"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &stored) != nil {
		return out
	}
	if a := stored.Arrival; a != nil && (*a == ArrivalAuto || *a == ArrivalPlayers) {
		out.Arrival = *a
	}
	if stored.Summons != nil && *stored.Summons == SummonsPlayers {
		out.Summons = SummonsPlayers
	}
	if n := stored.SummonsPerCharacter; n != nil && *n >= 1 && *n <= maxSummonsPerCharacter {
		out.SummonsPerCharacter = *n
	}
	if stored.MarkerHealth != nil && *stored.MarkerHealth == MarkerHealthHidden {
		out.MarkerHealth = MarkerHealthHidden
	}
	if stored.SpellAreas != nil && *stored.SpellAreas == SpellAreasPlayers {
		out.SpellAreas = SpellAreasPlayers
	}
	if stored.CastWithoutSlot != nil && *stored.CastWithoutSlot == CastWithoutSlotDMs {
		out.CastWithoutSlot = CastWithoutSlotDMs
	}
	if stored.Revive != nil && *stored.Revive == RevivePlayers {
		out.Revive = RevivePlayers
	}
	return out
}

// placement is what the settings let players place themselves.
func (s TableSettings) placement() access.TablePlacement {
	return access.TablePlacement{OwnCharacters: s.Arrival == ArrivalPlayers, Summons: s.Summons == SummonsPlayers}
}

// tableSettings merges a PATCH body into current; only the keys sent change.
func (f fields) tableSettings(current TableSettings) (TableSettings, error) {
	out := current
	if _, err := f.decode("arrival", &out.Arrival, false); err != nil {
		return current, err
	}
	if err := oneOf("arrival", out.Arrival, ArrivalDM, ArrivalAuto, ArrivalPlayers); err != nil {
		return current, err
	}
	if _, err := f.decode("summons", &out.Summons, false); err != nil {
		return current, err
	}
	if err := oneOf("summons", out.Summons, SummonsDMs, SummonsPlayers); err != nil {
		return current, err
	}
	if _, err := f.decode("summons_per_character", &out.SummonsPerCharacter, false); err != nil {
		return current, err
	}
	if out.SummonsPerCharacter < 1 || out.SummonsPerCharacter > maxSummonsPerCharacter {
		return current, httpx.Unprocessable("summons_per_character must be 1 to %d", maxSummonsPerCharacter)
	}
	if _, err := f.decode("marker_health", &out.MarkerHealth, false); err != nil {
		return current, err
	}
	if err := oneOf("marker_health", out.MarkerHealth, MarkerHealthCue, MarkerHealthHidden); err != nil {
		return current, err
	}
	if _, err := f.decode("spell_areas", &out.SpellAreas, false); err != nil {
		return current, err
	}
	if err := oneOf("spell_areas", out.SpellAreas, SpellAreasDMs, SpellAreasPlayers); err != nil {
		return current, err
	}
	if _, err := f.decode("cast_without_slot", &out.CastWithoutSlot, false); err != nil {
		return current, err
	}
	if err := oneOf("cast_without_slot", out.CastWithoutSlot, CastWithoutSlotPlayers, CastWithoutSlotDMs); err != nil {
		return current, err
	}
	if _, err := f.decode("revive", &out.Revive, false); err != nil {
		return current, err
	}
	if err := oneOf("revive", out.Revive, ReviveDMs, RevivePlayers); err != nil {
		return current, err
	}
	return out, nil
}

type tableSettingsPayload struct {
	Settings TableSettings `json:"settings"`
}

// UpdateVttTableSettings is PATCH /vtt/campaigns/{entity_id}/settings (DMs): how characters arrive, and
// whether players place summons. Everyone gets table.updated, so their tools follow.
func (h *TableRoutes) UpdateVttTableSettings(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	f, err := readFields(r, "arrival", "summons", "summons_per_character", "marker_health", "spell_areas",
		"cast_without_slot", "revive")
	if err != nil {
		writeError(w, r, err)
		return
	}
	var out TableSettings
	// merged into the settings as the locked row has them, so two DMs' changes don't undo each other
	err = h.write(ctx, id, access.ManageScenes, func(q *db.Queries, _ access.Campaign, st db.LockTableStateRow, userID uuid.UUID) ([]Event, error) {
		next, err := f.tableSettings(parseTableSettings(st.Settings))
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(next)
		if err != nil {
			return nil, err
		}
		if err := q.SetTableSettings(ctx, db.SetTableSettingsParams{Settings: raw, By: userID, CampaignID: id}); err != nil {
			return nil, err
		}
		out = next
		e, err := appendEvent(ctx, q, id, userID, nil, draft{typ: TableUpdated, audience: AudienceAll,
			payload: tableSettingsPayload{Settings: next}})
		return []Event{e}, err
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
