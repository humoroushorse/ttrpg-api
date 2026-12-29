package characters

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
	"github.com/humoroushorse/go_dnd/internal/sheet"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

// BuildRoll is a character's roll from its sheet at its current level and what's on it as it plays (its effects'
// spells, its conditions, its exhaustion, a die another character gave it), for the log's sheet rolls (the table's
// and the sheet page's). The caller has checked who may roll it (playlog.RollFromSheet).
func (h *CharacterRoutes) BuildRoll(ctx context.Context, _ uuid.UUID, id uuid.UUID, r sheetroll.Request) (
	sheetroll.Built, error) {
	q := db.New(h.master)
	snap, err := h.playSnapshot(ctx, q, id, r.DM)
	if err != nil {
		return sheetroll.Built{}, err
	}
	if r.Variants != nil {
		spells, err := variantSpells(ctx, q, r.Variants)
		if err != nil {
			return sheetroll.Built{}, err
		}
		snap = snap.WithVariants(spells)
	}
	return sheetroll.Build(sheet.Compute(snap), r)
}

// variantSpells: a spell gone from the catalog is left out.
func variantSpells(ctx context.Context, q *db.Queries, ids []uuid.UUID) ([]sheet.AlwaysOnSpell, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.VariantSpells(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]sheet.AlwaysOnSpell, 0, len(rows))
	for _, r := range rows {
		spell := sheet.AlwaysOnSpell{SpellID: r.SpellID, Slug: strings.TrimPrefix(r.Slug, "spell:"), Name: r.Name}
		if err := json.Unmarshal(r.Effects, &spell.Effects); err != nil {
			return nil, err
		}
		out = append(out, spell)
	}
	return out, nil
}

// alwaysOnSwitch is one of the character's Always on switches: an at-will cantrip it has that changes rolls or
// attacks (Guidance, True Strike), and whether it's on.
type alwaysOnSwitch struct {
	SpellID uuid.UUID `json:"spell_id"`
	Name    string    `json:"name"`
	On      bool      `json:"on"`
}

// alwaysOnAtoms are the effect atoms an Always on switch is for.
var alwaysOnAtoms = []string{"roll_bonus", "attack_variant"}

// alwaysOnSwitches is the character's cantrips (its picks and prepared, its feats' and traits') with an atom Always on
// is for, each on or not. A switch left on for a cantrip it no longer has is listed too, so it can be switched off.
func (h *CharacterRoutes) alwaysOnSwitches(ctx context.Context, q *db.Queries, characterID uuid.UUID) (
	[]alwaysOnSwitch, error) {
	have, err := h.TableSpells(ctx, characterID)
	if err != nil {
		return nil, err
	}
	year := have.Year
	if year == 0 {
		year = 2024
	}
	rows, err := q.CantripEffects(ctx, db.CantripEffectsParams{Ids: nonNil(have.Yours), Year: int32(year),
		Slugs: nonNil(have.GrantedSlugs), Names: nonNil(have.GrantedNames)})
	if err != nil {
		return nil, err
	}
	on, err := q.ListAlwaysOn(ctx, characterID)
	if err != nil {
		return nil, err
	}
	isOn := func(id uuid.UUID) bool {
		return slices.ContainsFunc(on, func(r db.ListAlwaysOnRow) bool { return r.SpellID == id })
	}
	out := []alwaysOnSwitch{}
	listed := func(id uuid.UUID) bool {
		return slices.ContainsFunc(out, func(s alwaysOnSwitch) bool { return s.SpellID == id })
	}
	for _, r := range rows {
		var atoms []sheet.Effect
		if err := json.Unmarshal(r.Effects, &atoms); err != nil {
			return nil, err
		}
		if !listed(r.ID) && slices.ContainsFunc(atoms, func(a sheet.Effect) bool { return slices.Contains(alwaysOnAtoms, a.Type) }) {
			out = append(out, alwaysOnSwitch{SpellID: r.ID, Name: r.Name, On: isOn(r.ID)})
		}
	}
	for _, r := range on {
		if !listed(r.SpellID) {
			out = append(out, alwaysOnSwitch{SpellID: r.SpellID, Name: r.Name, On: true})
		}
	}
	return out, nil
}

func nonNil[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// GetCharacterRollSituation is GET /characters/{entity_id}/roll-situation: the roll situation in the character's
// campaign, or with none its own.
func (h *CharacterRoutes) GetCharacterRollSituation(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	out, err := func() (map[string]any, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return nil, err
		}
		who, err := requireCharacter(ctx, db.New(h.replica), id, userID, access.ViewSheet)
		if err != nil {
			return nil, err
		}
		return h.rollSituationView(ctx, id, who.CampaignID != nil && who.Campaign.Role == access.DM)
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// rollSituationView is the situation as the strip shows it (RollSituation): every row, with whether it hurts and
// whether this viewer may leave it off a roll, and the Always on switches.
func (h *CharacterRoutes) rollSituationView(ctx context.Context, characterID uuid.UUID, dm bool) (
	map[string]any, error) {
	snap, err := h.playSnapshot(ctx, db.New(h.master), characterID, dm)
	if err != nil {
		return nil, err
	}
	switches, err := h.alwaysOnSwitches(ctx, db.New(h.replica), characterID)
	if err != nil {
		return nil, err
	}
	sit := sheet.Compute(snap).Situation
	return map[string]any{"bonuses": sit.Bonuses, "modes": sit.Modes, "always_on": switches}, nil
}
