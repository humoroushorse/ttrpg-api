package tabletop

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// characterActiveSpells are one character's active spells, with their areas, for its card.
func characterActiveSpells(ctx context.Context, q *db.Queries, campaignID, characterID uuid.UUID) ([]ActiveSpellRecord, error) {
	rows, err := q.ActiveSpells(ctx, db.ActiveSpellsParams{CampaignID: campaignID, CharacterIds: []uuid.UUID{characterID}})
	if err != nil || len(rows) == 0 {
		return []ActiveSpellRecord{}, err
	}
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	areas, err := q.ActiveSpellAreas(ctx, db.ActiveSpellAreasParams{Ids: ids, CampaignID: campaignID})
	if err != nil {
		return nil, err
	}
	bySpell := map[uuid.UUID][]uuid.UUID{}
	for _, a := range areas {
		if a.ActiveSpellID != nil {
			bySpell[*a.ActiveSpellID] = append(bySpell[*a.ActiveSpellID], a.ID)
		}
	}
	out := make([]ActiveSpellRecord, len(rows))
	for i, row := range rows {
		out[i] = activeSpellRecord(row, bySpell[row.ID])
	}
	return out, nil
}

// SheetSpells is the character sheet's Spells card (GET /characters/{id}/spells; docs/vtt/lld-dnd.md, "The sheet's
// Spells card"): the spells the character has, with where each comes from, and under the spellbook rule its
// spellbook's, marked when not prepared. The same entries as the table's lists; the caller has checked access.
func SheetSpells(ctx context.Context, conn db.DBTX, have CharacterSpells) ([]SpellEntry, error) {
	year := have.Year
	if year == 0 {
		year = 2024
	}
	ids := append(slices.Clone(have.Yours), have.Book...)
	rows, err := db.New(conn).TableSpells(ctx, db.TableSpellsParams{Ids: ids, Year: int32(year),
		Slugs: orEmpty(have.GrantedSlugs), Names: orEmpty(have.GrantedNames)})
	if err != nil {
		return nil, err
	}
	yours := map[uuid.UUID]bool{}
	for _, id := range have.Yours {
		yours[id] = true
	}
	out := []SpellEntry{}
	for _, row := range rows {
		key := ""
		switch {
		case slices.Contains(have.GrantedSlugs, row.Slug):
			key = row.Slug
		case slices.Contains(have.GrantedNames, strings.ToLower(row.Name)):
			key = strings.ToLower(row.Name)
		case !slices.Contains(ids, row.ID):
			continue
		}
		e := spellEntry(row, yours[row.ID] || key != "", false, nil, "spell:"+row.ID.String())
		e.From, e.InBook = "class", !e.Yours
		if key != "" {
			e.From, e.Limited = have.GrantedFrom[key], have.GrantedUses[key]
		}
		out = append(out, e)
	}
	return out, nil
}
