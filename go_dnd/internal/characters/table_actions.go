package characters

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
	"github.com/humoroushorse/go_dnd/internal/sheet"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
)

// The sheet's Actions tab (docs/vtt/lld-dnd.md, "The sheet's Actions tab and limited uses"), and what the action
// lists read besides the spells: feats and items with their text, and what limited uses count from.

// tableExtras fills in the lists' feats, items, class table, proficiency bonus and ability modifiers.
func tableExtras(ctx context.Context, q *db.Queries, id uuid.UUID, sh sheet.Sheet, out *tabletop.CharacterSpells) error {
	out.ProficiencyBonus = sh.ProficiencyBonus.Value
	for _, r := range sh.Resources {
		out.Resources = append(out.Resources, tabletop.CharacterResource{Code: r.Code, Name: r.Name, Feature: r.Feature,
			Max: r.Max, ShortRest: r.ShortRest, Pool: r.Pool})
	}
	for _, g := range sh.GrantedActions {
		out.GrantedActions = append(out.GrantedActions, tabletop.GrantedAction{Source: g.Source, Action: g.Action,
			Actions: g.Actions, Text: g.Text})
	}
	out.Modifiers = make(map[string]int, len(sh.Abilities))
	for code, a := range sh.Abilities {
		out.Modifiers[code] = a.Modifier
	}
	glossary, err := q.ActionGlossary(ctx)
	if err != nil {
		return err
	}
	out.ActionRules = make(map[string]string, len(glossary))
	for _, g := range glossary {
		out.ActionRules[strings.ToLower(g.Name)] = g.Description
	}
	feats, err := q.FeatsForActions(ctx, id)
	if err != nil {
		return err
	}
	for _, f := range feats {
		out.Feats = append(out.Feats, tabletop.CharacterFeature{Name: f.Name, Source: "Feat",
			Text: tabletop.PlainText(f.Description)})
	}
	items, err := q.ItemsForActions(ctx, id)
	if err != nil {
		return err
	}
	spells, err := itemSpells(ctx, q, items)
	if err != nil {
		return err
	}
	for _, it := range items {
		year := 0
		if it.ItemYear != nil {
			year = int(*it.ItemYear)
		}
		out.Items = append(out.Items, tabletop.CharacterItem{ID: it.ID, Name: it.Name, Category: deref(it.Category),
			Subcategory: deref(it.Subcategory), Rarity: deref(it.Rarity), Equipped: it.Equipped, Attuned: it.Attuned,
			RequiresAttunement: it.RequiresAttunement, Text: it.Description, Quantity: int(it.Quantity),
			ChargesUsed: int(it.ChargesUsed), RechargePending: it.RechargePending, Spells: spells.of(year)})
	}
	return nil
}

// spellsByEdition are catalog spells by lower-case name, then edition year.
type spellsByEdition map[string]map[int]tabletop.ItemSpell

// of is every name's spell in the item's edition, else its newest.
func (s spellsByEdition) of(year int) map[string]tabletop.ItemSpell {
	out := make(map[string]tabletop.ItemSpell, len(s))
	for name, editions := range s {
		best, bestYear := tabletop.ItemSpell{}, -1
		for y, spell := range editions {
			if y == year || (bestYear != year && y > bestYear) {
				best, bestYear = spell, y
			}
		}
		out[name] = best
	}
	return out
}

// itemSpells looks up the spells the items' texts say they cast, one query for them all.
func itemSpells(ctx context.Context, q *db.Queries, items []db.ItemsForActionsRow) (spellsByEdition, error) {
	var names []string
	for _, it := range items {
		for _, o := range tabletop.CastOptionsOf(it.Description) {
			names = append(names, strings.ToLower(o.Name))
		}
	}
	out := spellsByEdition{}
	if len(names) == 0 {
		return out, nil
	}
	rows, err := q.SpellsByNames(ctx, names)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if out[row.NameKey] == nil {
			out[row.NameKey] = map[int]tabletop.ItemSpell{}
		}
		if _, seen := out[row.NameKey][int(row.DndVersionYear)]; !seen {
			out[row.NameKey][int(row.DndVersionYear)] = tabletop.ItemSpell{ID: row.ID, Level: int(row.Level)}
		}
	}
	return out, nil
}

type sheetActions struct {
	CharacterID uuid.UUID              `json:"character_id"`
	Edition     int                    `json:"edition"`
	CampaignID  *uuid.UUID             `json:"campaign_id"`
	Actions     []tabletop.ActionEntry `json:"actions"`
	LimitedUses []tabletop.LimitedUse  `json:"limited_uses"`
}

// ReadCharacterActions is GET /characters/{entity_id}/actions: the sheet's Actions tab, for whoever may see its
// sheet. How many uses are used comes from its campaign's play state, for whoever may edit it and the campaign's DMs.
func (h *CharacterRoutes) ReadCharacterActions(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	out, err := func() (sheetActions, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return sheetActions{}, err
		}
		q := db.New(h.replica)
		who, err := requireCharacter(ctx, q, id, userID, access.ViewSheet)
		if err != nil {
			return sheetActions{}, err
		}
		have, err := h.TableSpells(ctx, id)
		if err != nil {
			return sheetActions{}, err
		}
		out := sheetActions{CharacterID: id}
		var used map[string]int16
		// the uses are the character's, in a campaign or not
		if who.Can(access.EditBuild) || who.Campaign.Role == access.DM {
			raw, err := q.CharacterUsesUsed(ctx, id)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return sheetActions{}, err
			}
			used, out.CampaignID = tabletop.ParseUsesUsed(raw), who.CampaignID
		}
		out.Edition, out.Actions, out.LimitedUses = tabletop.SheetActions(have, used)
		return out, nil
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
