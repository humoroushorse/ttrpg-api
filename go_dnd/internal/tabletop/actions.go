package tabletop

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/humoroushorse/go_dnd/internal/rules"
)

// A character's actions (docs/vtt/lld-dnd.md, "Actions and movement on a turn"): what it can do with its action,
// bonus action and reaction, for the frame's lists. The edition's standard actions, a Rogue's Cunning Action, and
// its spells by casting time; each with whether it's starred and when it was last used.

// What an action or a spell takes.
const (
	UsesAction      = "action"
	UsesBonusAction = "bonus_action"
	UsesReaction    = "reaction"
	// a minute or more: rituals, Identify, Find Familiar
	UsesLonger = "longer"
	// none named: a feature with limited uses (Sneak Attack, Lucky); not for action.take
	UsesOther = "other"
)

// ActionTake is action.take: a standard action (Dash, Dodge, ...) on the character's or marker's turn.
const ActionTake = "action.take"

// The standard actions that do more than mark the action used.
const (
	ActionDash      = "dash"
	ActionDodge     = "dodge"
	ActionDisengage = "disengage"
)

type standardAction struct{ code, name string }

// standardActions are each edition's actions anyone can take.
var standardActions = map[int][]standardAction{
	2024: {{"attack", "Attack"}, {ActionDash, "Dash"}, {ActionDisengage, "Disengage"}, {ActionDodge, "Dodge"},
		{"help", "Help"}, {"hide", "Hide"}, {"influence", "Influence"}, {"magic", "Magic"}, {"ready", "Ready"},
		{"search", "Search"}, {"study", "Study"}, {"utilize", "Utilize"}},
	2014: {{"attack", "Attack"}, {ActionDash, "Dash"}, {ActionDisengage, "Disengage"}, {ActionDodge, "Dodge"},
		{"help", "Help"}, {"hide", "Hide"}, {"ready", "Ready"}, {"search", "Search"}, {"use_an_object", "Use an Object"}},
}

var actionCommandFields = map[string][]string{
	ActionTake: {"character_id", "token_id", "action", "uses", "entry_key", "item_charges", "last_charge_roll"},
}

// CharacterResource is a class resource the sheet counts (Rage's uses): its code, name, the feature that spends it,
// how many, and what a short rest gives back (RegainOne, RegainAll, RegainNone).
type CharacterResource struct {
	Code, Name, Feature string
	Max                 int
	ShortRest           string
	Pool                bool
}

// GrantedAction is what a feature lets the character do (a granted_action atom): standard actions at its cost
// (bonus, reaction, action) or, with none, what its text says (Alert's Initiative Swap, special).
type GrantedAction struct {
	Source  string
	Action  string
	Actions []string
	Text    string
}

// CharacterSpells is what a character can cast. The characters package computes it (it imports this one, so main
// hands its function over with Table.SetCharacterSpells).
type CharacterSpells struct {
	// what it has: its picks, prepared spells, and those its feats and traits grant (by slug or lowercase name)
	Yours        []uuid.UUID
	GrantedSlugs []string
	GrantedNames []string
	// what it could prepare: its class's list up to its highest slot, or its spellbook
	Castable []uuid.UUID
	// under the spellbook rule: the spellbook's, cast once prepared
	Book []uuid.UUID
	// a granted spell's feat or trait, and how often it may be cast ("1/long rest"), by slug or lowercase name
	GrantedFrom map[string]string
	GrantedUses map[string]string
	// what else it can do: its class, subclass and species features up to its level, and its feats, with their
	// text; its attacks as the sheet has them; the items it carries
	Features []CharacterFeature
	Feats    []CharacterFeature
	Attacks  []CharacterAttack
	Items    []CharacterItem
	// its class's slug, name and year, and its level
	Class     string
	ClassName string
	Year      int
	Level     int
	// its class resources (the sheet's, from uses atoms) and what its features let it do (Cunning Action)
	Resources      []CharacterResource
	GrantedActions []GrantedAction
	// for its limited uses: its proficiency bonus, its ability modifiers
	ProficiencyBonus int
	Modifiers        map[string]int
	// the 2024 rules glossary's text of each standard action, by lowercase name (2014 has no glossary)
	ActionRules map[string]string
}

// SpellsFunc computes a character's spells. The caller has checked access.
type SpellsFunc func(ctx context.Context, characterID uuid.UUID) (CharacterSpells, error)

// ActionEntry is one entry of a list besides the spells (VttCharacterActions.actions): a standard action, an attack,
// or a feature (a monster's action) whose text names what it takes.
type ActionEntry struct {
	Key  string `json:"key"`
	Code string `json:"code"`
	Name string `json:"name"`
	Uses string `json:"uses"`
	// standard, attack, feature, feat or item
	Kind string `json:"kind"`
	// an attack's numbers, a feature's first sentence; where a feature comes from
	Detail string `json:"detail,omitempty"`
	Source string `json:"source,omitempty"`
	// the sheet attack's key
	Attack string `json:"attack,omitempty"`
	// a standard action's rules text (HTML), from the glossary; 2024 only
	RulesHTML string `json:"rules_html,omitempty"`
	// its limited uses' key; an item's inventory row and tags
	LimitedKey string          `json:"limited_key,omitempty"`
	Item       *ActionItemInfo `json:"item,omitempty"`
	Favorite   bool            `json:"favorite"`
	UsedAt     *time.Time      `json:"used_at,omitempty"`
}

// SpellEntry is one spell in the lists (VttCharacterActions.spells).
type SpellEntry struct {
	Key        string    `json:"key"`
	SpellID    uuid.UUID `json:"spell_id"`
	Name       string    `json:"name"`
	Slug       string    `json:"slug"`
	SourceSlug string    `json:"source_slug"`
	Level      int32     `json:"level"`
	Uses       string    `json:"uses"`
	// for one that takes longer: "minute" or "hour", and how many
	CastingUnit   string     `json:"casting_unit,omitempty"`
	CastingAmount int32      `json:"casting_amount,omitempty"`
	Ritual        bool       `json:"ritual"`
	Concentration bool       `json:"concentration"`
	DurationKind  string     `json:"duration_kind,omitempty"`
	Duration      *Duration  `json:"duration,omitempty"`
	AreaShapes    []string   `json:"area_shapes"`
	HasSummon     bool       `json:"has_summon"`
	Yours         bool       `json:"yours"`
	Favorite      bool       `json:"favorite"`
	UsedAt        *time.Time `json:"used_at,omitempty"`
	// where it comes from: "class", or a feat's or trait's name; how often a granted one may be cast
	From    string `json:"from,omitempty"`
	Limited string `json:"limited,omitempty"`
	// in the spellbook, not prepared (the spellbook rule)
	InBook bool `json:"in_book,omitempty"`
}

type characterActions struct {
	CharacterID *uuid.UUID    `json:"character_id,omitempty"`
	TokenID     *uuid.UUID    `json:"token_id,omitempty"`
	Edition     int           `json:"edition"`
	Actions     []ActionEntry `json:"actions"`
	LimitedUses []LimitedUse  `json:"limited_uses"`
	Spells      []SpellEntry  `json:"spells"`
}

// actionKey names a list's entry for its star and last use.
var actionKey = regexp.MustCompile(`^((spell|item):[0-9a-f-]{36}|(action|bonus_action):[a-z_]{1,40}|attack:(item:[0-9a-f-]{36}|unarmed)|(feature|feat):[a-z0-9-]{1,80})$`)

// ReadVttCharacterActions is GET /vtt/campaigns/{entity_id}/characters/{character_id}/actions: what a character
// can do, for the DMs and whoever may edit it.
func (h *TableRoutes) ReadVttCharacterActions(w http.ResponseWriter, r *http.Request, id api.EntityId,
	characterID api.CharacterId, p api.ReadVttCharacterActionsParams) {
	ctx := r.Context()
	out, err := func() (characterActions, error) {
		q := db.New(h.replica)
		viewer, err := h.characterViewer(ctx, q, id, (*string)(p.ViewAs))
		if err != nil {
			return characterActions{}, err
		}
		if !viewer.Known[characterID] {
			return characterActions{}, httpx.NotFound("Character %s not found", characterID)
		}
		if !viewer.fullHealth(characterID) {
			return characterActions{}, httpx.Forbidden("only the campaign's DMs and its player see its actions")
		}
		if h.table.spells == nil {
			return characterActions{}, fmt.Errorf("the table has no spell lists (Table.SetCharacterSpells wasn't called)")
		}
		return characterActionsOf(ctx, q, id, characterID, h.table.spells)
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// characterViewer is the caller's viewer, or the player's a DM views the table as.
func (h *TableRoutes) characterViewer(ctx context.Context, q *db.Queries, campaignID uuid.UUID, viewAsParam *string) (*Viewer, error) {
	userID, err := h.users.CurrentUserID(ctx)
	if err != nil {
		return nil, err
	}
	who, err := require(ctx, q, campaignID, userID, access.ViewTable)
	if err != nil {
		return nil, err
	}
	view, err := viewAs(ctx, q, who, userID, viewAsParam)
	if err != nil {
		return nil, err
	}
	if view != nil {
		userID, who = view.UserID, view.Campaign
	}
	characters, err := q.CampaignCharacterEditors(ctx, db.CampaignCharacterEditorsParams{CampaignID: campaignID, UserID: userID})
	if err != nil {
		return nil, err
	}
	return NewViewer(userID, who, nil, nil, characters), nil
}

func characterActionsOf(ctx context.Context, q *db.Queries, campaignID, characterID uuid.UUID, spellsOf SpellsFunc) (characterActions, error) {
	raw, err := q.CampaignRules(ctx, campaignID)
	if err != nil {
		return characterActions{}, err
	}
	ruleSet, err := rules.Parse(raw, rules.Default())
	if err != nil {
		ruleSet = rules.Default()
	}
	edition := ruleSet.Edition
	if _, ok := standardActions[edition]; !ok {
		edition = 2024
	}
	have, err := spellsOf(ctx, characterID)
	if err != nil {
		return characterActions{}, err
	}
	play, err := loadPlayState(ctx, q, characterID)
	if err != nil {
		return characterActions{}, err
	}
	marks, err := q.CharacterActions(ctx, db.CharacterActionsParams{CampaignID: campaignID, CharacterID: characterID})
	if err != nil {
		return characterActions{}, err
	}
	byKey := make(map[string]db.DndVttCharacterAction, len(marks))
	for _, m := range marks {
		byKey[m.ActionKey] = m
	}
	mark := func(key string) (bool, *time.Time) {
		m, ok := byKey[key]
		if !ok || !m.UsedAt.Valid {
			return m.Favorite, nil
		}
		at := m.UsedAt.Time.UTC()
		return m.Favorite, &at
	}
	actions, limited := entriesOf(edition, have, play.UsesUsed)
	out := characterActions{CharacterID: &characterID, Edition: edition, Actions: actions, LimitedUses: limited,
		Spells: []SpellEntry{}}
	for i := range out.Actions {
		out.Actions[i].Favorite, out.Actions[i].UsedAt = mark(out.Actions[i].Key)
	}
	year := have.Year
	if year == 0 {
		year = edition
	}
	ids := append(slices.Clone(have.Yours), have.Castable...)
	rows, err := q.TableSpells(ctx, db.TableSpellsParams{Ids: ids, Year: int32(year), Slugs: orEmpty(have.GrantedSlugs),
		Names: orEmpty(have.GrantedNames)})
	if err != nil {
		return characterActions{}, err
	}
	yours := map[uuid.UUID]bool{}
	for _, id := range have.Yours {
		yours[id] = true
	}
	for _, row := range rows {
		granted := slices.Contains(have.GrantedSlugs, row.Slug) || slices.Contains(have.GrantedNames, strings.ToLower(row.Name))
		// a granted slug or name matches the edition's spell; the ids stand for themselves
		if !slices.Contains(ids, row.ID) && !granted {
			continue
		}
		key := "spell:" + row.ID.String()
		favorite, used := mark(key)
		out.Spells = append(out.Spells, spellEntry(row, yours[row.ID] || granted, favorite, used, key))
	}
	return out, nil
}

func spellEntry(row db.TableSpellsRow, yours, favorite bool, used *time.Time, key string) SpellEntry {
	e := SpellEntry{Key: key, SpellID: row.ID, Name: row.Name, Slug: row.Slug, SourceSlug: row.SourceSlug,
		Level: row.Level, Uses: castingUses(row.ActivationCost), Ritual: row.IsRitual,
		Concentration: row.Sustain != nil && *row.Sustain == "concentration", AreaShapes: orEmpty(row.AreaShapes),
		HasSummon: row.HasSummon != nil && *row.HasSummon, Yours: yours, Favorite: favorite, UsedAt: used}
	if e.Uses == UsesLonger && row.ActivationCost != nil {
		e.CastingUnit = *row.ActivationCost
		if row.ActivationAmount != nil {
			e.CastingAmount = *row.ActivationAmount
		}
	}
	if row.DurationKind != nil {
		e.DurationKind = *row.DurationKind
	}
	if row.DurationAmount != nil && row.DurationUnit != nil {
		e.Duration = &Duration{Amount: int(*row.DurationAmount), Unit: durationUnit(*row.DurationUnit)}
	}
	return e
}

// castingUses is what a casting time takes; one the data doesn't name is an action.
func castingUses(cost *string) string {
	if cost == nil {
		return UsesAction
	}
	switch *cost {
	case UsesBonusAction, UsesReaction:
		return *cost
	case "minute", "hour":
		return UsesLonger
	}
	return UsesAction
}

// durationUnit is a catalog duration's unit as an effect's: round → rounds.
func durationUnit(unit string) string {
	switch unit {
	case "round", "minute", "hour", "day":
		return unit + "s"
	}
	return unit
}

func orEmpty[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// SetVttActionFavorite is PUT /vtt/campaigns/{entity_id}/characters/{character_id}/actions/{action_key}: stars an
// entry of the character's lists, or takes its star off, for the DMs and whoever may edit it.
func (h *TableRoutes) SetVttActionFavorite(w http.ResponseWriter, r *http.Request, id api.EntityId,
	characterID api.CharacterId, key string) {
	ctx := r.Context()
	f, err := readFields(r, "favorite")
	if err != nil {
		writeError(w, r, err)
		return
	}
	var favorite bool
	if present, err := f.decode("favorite", &favorite, false); err != nil || !present {
		writeError(w, r, firstErr(err, httpx.Unprocessable("favorite: field required")))
		return
	}
	if !actionKey.MatchString(key) {
		writeError(w, r, httpx.Unprocessable("action_key: spell:<id>, item:<id>, action:<code>, bonus_action:<code>, attack:item:<id>, attack:unarmed, feature:<slug> or feat:<slug>"))
		return
	}
	err = h.write(ctx, id, access.ViewTable, func(q *db.Queries, who access.Campaign, _ db.LockTableStateRow, userID uuid.UUID) ([]Event, error) {
		characters, err := q.CampaignCharacterEditors(ctx, db.CampaignCharacterEditorsParams{CampaignID: id, UserID: userID})
		if err != nil {
			return nil, err
		}
		viewer := NewViewer(userID, who, nil, nil, characters)
		if !viewer.Known[characterID] {
			return nil, httpx.NotFound("Character %s not found", characterID)
		}
		if !viewer.fullHealth(characterID) {
			return nil, httpx.Forbidden("only the campaign's DMs and its player star its actions")
		}
		return nil, q.SetActionFavorite(ctx, db.SetActionFavoriteParams{CampaignID: id, CharacterID: characterID,
			ActionKey: key, Favorite: favorite, By: userID})
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// usedAction marks a character's entry as just used, for the lists' Recently used.
func (c *command) usedAction(characterID uuid.UUID, key string) error {
	return c.q.UseAction(c.ctx, db.UseActionParams{CampaignID: c.scene.CampaignID, CharacterID: characterID,
		ActionKey: key, By: c.userID})
}
