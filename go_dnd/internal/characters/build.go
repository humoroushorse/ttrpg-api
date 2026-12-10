package characters

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
	"github.com/humoroushorse/go_dnd/internal/rules"
)

// Choice is one choice the player made, at the level it was made.
type Choice struct {
	ID              uuid.UUID       `json:"id"`
	Level           int32           `json:"level"`
	Kind            string          `json:"kind"`
	Slot            string          `json:"slot"`
	GrantedByID     *uuid.UUID      `json:"granted_by_id"`
	SpeciesID       *uuid.UUID      `json:"species_id"`
	SubclassID      *uuid.UUID      `json:"subclass_id"`
	BackgroundID    *uuid.UUID      `json:"background_id"`
	FeatID          *uuid.UUID      `json:"feat_id"`
	SpellID         *uuid.UUID      `json:"spell_id"`
	ItemID          *uuid.UUID      `json:"item_id"`
	RefName         string          `json:"ref_name,omitempty"` // the picked entry's name
	Value           json.RawMessage `json:"value"`
	OverridesFilter bool            `json:"overrides_filter"`
}

// Item is an item the character carries.
type Item struct {
	ID                uuid.UUID  `json:"id"`
	ItemID            *uuid.UUID `json:"item_id"`
	ItemName          *string    `json:"item_name"`
	ItemSlug          *string    `json:"item_slug"`
	CustomName        *string    `json:"custom_name"`
	CustomDescription *string    `json:"custom_description"`
	Quantity          int32      `json:"quantity"`
	Equipped          bool       `json:"equipped"`
	Attuned           bool       `json:"attuned"`
	LevelReceived     *int32     `json:"level_received"`
	Note              *string    `json:"note"`
	GrantedByID       *uuid.UUID `json:"granted_by_id"`
	// a campaign DM's gift: a custom one's name and description are the DMs' to change
	GivenBy         *uuid.UUID `json:"given_by"`
	GivenCampaignID *uuid.UUID `json:"given_campaign_id"`
}

// PreparedSpell is a class spell the character has prepared.
type PreparedSpell struct {
	SpellID    uuid.UUID `json:"spell_id"`
	ClassID    uuid.UUID `json:"class_id"`
	SpellName  string    `json:"spell_name"`
	SpellSlug  string    `json:"spell_slug"`
	SpellLevel int32     `json:"spell_level"`
	ClassSlug  string    `json:"class_slug"`
}

// Modifier is a boon or bane.
type Modifier struct {
	ID        uuid.UUID       `json:"id"`
	Label     string          `json:"label"`
	Note      *string         `json:"note"`
	Target    string          `json:"target"`
	Op        string          `json:"op"`
	Value     json.RawMessage `json:"value"`
	FromLevel *int32          `json:"from_level"`
	Active    bool            `json:"active"`
	AddedAs   string          `json:"added_as"`
	// given by this campaign's DM: it counts only while the character is in it, and only its DMs change it
	CampaignID *uuid.UUID `json:"campaign_id"`
}

func toChoice(c db.DndCharacterChoice, refName string) Choice {
	return Choice{ID: c.ID, Level: c.Level, Kind: c.Kind, Slot: c.Slot, GrantedByID: c.GrantedByID, SpeciesID: c.SpeciesID,
		SubclassID: c.SubclassID, BackgroundID: c.BackgroundID, FeatID: c.FeatID, SpellID: c.SpellID, ItemID: c.ItemID,
		RefName: refName, Value: c.Value, OverridesFilter: c.OverridesFilter}
}

func toItem(i db.DndCharacterItem, name, slug *string) Item {
	return Item{ID: i.ID, ItemID: i.ItemID, ItemName: name, ItemSlug: slug, CustomName: i.CustomName,
		CustomDescription: i.CustomDescription, Quantity: i.Quantity, Equipped: i.Equipped, Attuned: i.Attuned,
		LevelReceived: i.LevelReceived, Note: i.Note, GrantedByID: i.GrantedByID, GivenBy: i.GivenBy,
		GivenCampaignID: i.GivenCampaignID}
}

func toModifier(m db.DndCharacterModifier) Modifier {
	return Modifier{ID: m.ID, Label: m.Label, Note: m.Note, Target: m.Target, Op: m.Op, Value: m.Value,
		FromLevel: m.FromLevel, Active: m.Active, AddedAs: m.AddedAs, CampaignID: m.CampaignID}
}

// loadBuild fills in the character's choices, items, prepared spells and modifiers.
func loadBuild(ctx context.Context, q *db.Queries, id uuid.UUID, out *Detail) error {
	choices, err := q.ListChoices(ctx, id)
	if err != nil {
		return err
	}
	out.Choices = make([]Choice, len(choices))
	for i, c := range choices {
		out.Choices[i] = toChoice(c.DndCharacterChoice, c.RefName)
	}
	items, err := q.ListItems(ctx, id)
	if err != nil {
		return err
	}
	out.Items = make([]Item, len(items))
	for i, it := range items {
		out.Items[i] = toItem(it.DndCharacterItem, it.ItemName, it.ItemSlug)
	}
	spells, err := q.ListPreparedSpells(ctx, id)
	if err != nil {
		return err
	}
	out.PreparedSpells = make([]PreparedSpell, len(spells))
	for i, s := range spells {
		out.PreparedSpells[i] = PreparedSpell{SpellID: s.SpellID, ClassID: s.ClassID, SpellName: s.SpellName,
			SpellSlug: s.SpellSlug, SpellLevel: s.SpellLevel, ClassSlug: s.ClassSlug}
	}
	mods, err := q.ListModifiers(ctx, id)
	if err != nil {
		return err
	}
	out.Modifiers = make([]Modifier, len(mods))
	for i, m := range mods {
		out.Modifiers[i] = toModifier(m)
	}
	return nil
}

// charState is what most writes need to know about the character.
type charState struct {
	row        db.DndCharacter
	campaignID uuid.UUID
	rules      rules.Rules
	from       string // campaign | character
}

// loadState reads the character for a route that has already checked access (requireCharacter).
func loadState(ctx context.Context, q *db.Queries, id uuid.UUID) (charState, error) {
	row, err := q.GetCharacter(ctx, id)
	if err != nil {
		return charState{}, err
	}
	r, from, err := effectiveRules(ctx, q, row.DndCharacter, row.CampaignID)
	return charState{row: row.DndCharacter, campaignID: row.CampaignID, rules: r, from: from}, err
}

// checkEntry refuses a catalog entry the rules don't offer, or one deleted from the catalog. A
// character with its own rules may pick it anyway with override (stored as overrides_filter); a
// campaign's rules are limits.
func checkEntry(ctx context.Context, q *db.Queries, st charState, category string, id uuid.UUID, override bool) error {
	e, err := q.EntryForRules(ctx, db.EntryForRulesParams{Category: category, ID: id, BaseEdition: int32(st.rules.Edition)})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && e.Deleted) {
		return httpx.Unprocessable("%s_id: %s %s not found", category, category, id)
	}
	if err != nil {
		return err
	}
	ok, why := st.rules.Allows(rules.Entry{Category: category, Year: int(e.DndVersionYear), UnearthedArcana: e.IsUnearthedArcana,
		SourceSlug: e.SourceSlug, BaseEditionHasIt: e.BaseHasVersion})
	switch {
	case ok:
		return nil
	case override && st.from == "character":
		return nil
	case st.from == "character":
		return httpx.Unprocessable("%s_id: %s is outside this character's rules (%s); send overrides_filter: true to pick it anyway", category, e.Name, why)
	default:
		return httpx.Unprocessable("%s_id: %s isn't allowed in this campaign (%s)", category, e.Name, why)
	}
}

// Issue is a rule the character breaks.
type Issue struct {
	Category string    `json:"category"`
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Reason   string    `json:"reason"`
	Approved bool      `json:"approved"` // the DM accepted it as an exception
	Note     *string   `json:"note,omitempty"`
}

// Violations lists the catalog entries the character uses that ruleSet doesn't offer (or that were
// deleted from the catalog). Campaigns use it before adding a character and after a rules change.
func Violations(ctx context.Context, q *db.Queries, characterID uuid.UUID, ruleSet rules.Rules) ([]Issue, error) {
	picks, err := q.CharacterPicks(ctx, db.CharacterPicksParams{CharacterID: characterID, BaseEdition: int32(ruleSet.Edition)})
	if err != nil {
		return nil, err
	}
	issues := []Issue{}
	for _, p := range picks {
		if p.Deleted {
			issues = append(issues, Issue{Category: p.Category, ID: p.RefID, Name: p.Name, Reason: "removed from the catalog"})
			continue
		}
		ok, why := ruleSet.Allows(rules.Entry{Category: p.Category, Year: int(p.DndVersionYear), UnearthedArcana: p.IsUnearthedArcana,
			SourceSlug: p.SourceSlug, BaseEditionHasIt: p.BaseHasVersion})
		if !ok {
			issues = append(issues, Issue{Category: p.Category, ID: p.RefID, Name: p.Name, Reason: why})
		}
	}
	return issues, nil
}
