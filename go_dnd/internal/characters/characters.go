// Package characters serves /api/v1/characters: a character, its rules, and its planned levels.
// Owner only for now: someone else's character is a 404.
//
// Every write runs in one transaction that locks the character, bumps its version, and adds a
// character_change row. Two headers support offline sync (CHARACTER_PLAN.md section 11):
//
//	If-Match: <version>   the write is a 409 if the character changed since that version
//	Op-Id: <uuid>         a replayed operation that was already applied isn't applied again
package characters

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/identity"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
	"github.com/humoroushorse/go_dnd/internal/rules"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
)

// CharacterRoutes serves the character routes.
type CharacterRoutes struct {
	master, replica *pgxpool.Pool
	users           *identity.Resolver
	// a character leaving its campaign, or deleted, leaves open tables through it
	table *tabletop.Table
	// the campaign's own stream: group inventory changes
	feed *campaignfeed.Feed
}

// NewRoutes reads from replica, writes through master, tells open tables through table and the campaign's streams
// through feed.
func NewRoutes(master, replica *pgxpool.Pool, users *identity.Resolver, table *tabletop.Table,
	feed *campaignfeed.Feed) *CharacterRoutes {
	return &CharacterRoutes{master: master, replica: replica, users: users, table: table, feed: feed}
}

// writeTxKey carries a write's transaction to the few changes that also log table events (taking the
// character out of its campaign), which need it beyond this package's queries.
type writeTxKey struct{}

// ClassRef names a level's class.
type ClassRef struct {
	ID             uuid.UUID `json:"id"`
	Slug           string    `json:"slug"`
	Name           string    `json:"name"`
	DndVersionYear int32     `json:"dnd_version_year"`
	SourceSlug     string    `json:"source_slug"`
}

// Level is one planned level.
type Level struct {
	ID       uuid.UUID       `json:"id"`
	Level    int32           `json:"level"`
	Class    ClassRef        `json:"class"`
	HPMethod string          `json:"hp_method"`
	HPValue  *int32          `json:"hp_value"`
	HPRolls  json.RawMessage `json:"hp_rolls"`
}

// Character is a character as the API returns it.
type Character struct {
	ID               uuid.UUID       `json:"id"`
	OwnerID          uuid.UUID       `json:"owner_id"`
	Name             string          `json:"name"`
	CampaignID       *uuid.UUID      `json:"campaign_id"`
	CurrentLevel     int32           `json:"current_level"`
	Rules            rules.Rules     `json:"rules"`
	RulesFrom        string          `json:"rules_from"` // campaign | character
	AbilityMethod    string          `json:"ability_method"`
	BaseScores       json.RawMessage `json:"base_scores"`
	AbilityRolls     json.RawMessage `json:"ability_rolls"`
	AbilityRollCount int32           `json:"ability_roll_count"`
	Currency         json.RawMessage `json:"currency"`
	Details          json.RawMessage `json:"details"`
	Play             Play            `json:"play"`
	Version          int32           `json:"version"`
	CreatedAt        string          `json:"created_at"`
	CreatedBy        *uuid.UUID      `json:"created_by"`
	UpdatedAt        string          `json:"updated_at"`
	UpdatedBy        *uuid.UUID      `json:"updated_by"`
	// what the caller may do with it (the list fills in owner and editor only)
	Viewer *Viewer `json:"viewer,omitempty"`
}

// Play is the character's own play settings, used when it has no campaign (in one, the campaign's decide).
type Play struct {
	// app: the server rolls its dice; players: its player rolls real dice and enters the results
	Dice string `json:"dice"`
}

// Detail is a character with its whole build: what GET /characters/{id} and every write answer with.
type Detail struct {
	Character
	Levels         []Level         `json:"levels"`
	Choices        []Choice        `json:"choices"`
	Items          []Item          `json:"items"`
	PreparedSpells []PreparedSpell `json:"prepared_spells"`
	Modifiers      []Modifier      `json:"modifiers"`
}

func notFound(id uuid.UUID) error { return httpx.NotFound("Character %s not found", id) }

// effectiveRules is the campaign's rules when the character is in one, otherwise its own.
func effectiveRules(ctx context.Context, q *db.Queries, c db.DndCharacter, campaignID uuid.UUID) (rules.Rules, string, error) {
	if campaignID != uuid.Nil {
		raw, err := q.CampaignRules(ctx, campaignID)
		if err == nil {
			r, parseErr := rules.Parse(raw, rules.Default())
			if parseErr != nil {
				r = rules.Default()
			}
			return r, "campaign", nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return rules.Rules{}, "", err
		}
	}
	r, err := rules.Parse(c.Rules, rules.Default())
	if err != nil {
		r = rules.Default()
	}
	return r, "character", nil
}

func toCharacter(c db.DndCharacter, campaignID uuid.UUID, r rules.Rules, from string) Character {
	out := Character{
		ID: c.ID, OwnerID: c.OwnerID, Name: c.Name, CurrentLevel: c.CurrentLevel, Rules: r, RulesFrom: from,
		AbilityMethod: c.AbilityMethod, BaseScores: c.BaseScores, AbilityRolls: c.AbilityRolls,
		AbilityRollCount: c.AbilityRollCount, Currency: c.Currency, Details: c.Details,
		Play: Play{Dice: access.CharacterPlay(c.Play).Dice}, Version: c.Version,
		CreatedAt: httpx.Timestamp(c.CreatedAt.Time), CreatedBy: c.CreatedBy,
		UpdatedAt: httpx.Timestamp(c.UpdatedAt.Time), UpdatedBy: c.UpdatedBy,
	}
	if campaignID != uuid.Nil {
		out.CampaignID = &campaignID
	}
	return out
}

// load is the character as the API returns it, for a route that has already checked access.
func (h *CharacterRoutes) load(ctx context.Context, q *db.Queries, id uuid.UUID) (Detail, error) {
	row, err := q.GetCharacter(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, notFound(id)
	}
	if err != nil {
		return Detail{}, err
	}
	r, from, err := effectiveRules(ctx, q, row.DndCharacter, row.CampaignID)
	if err != nil {
		return Detail{}, err
	}
	out := Detail{Character: toCharacter(row.DndCharacter, row.CampaignID, r, from)}
	levels, err := q.ListLevels(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	out.Levels = make([]Level, len(levels))
	for i, l := range levels {
		out.Levels[i] = Level{ID: l.ID, Level: l.Level, HPMethod: l.HpMethod, HPValue: l.HpValue, HPRolls: l.HpRolls,
			Class: ClassRef{ID: l.ClassID, Slug: l.ClassSlug, Name: l.ClassName, DndVersionYear: l.ClassYear, SourceSlug: l.ClassSourceSlug}}
	}
	if err := loadBuild(ctx, q, id, &out); err != nil {
		return Detail{}, err
	}
	return out, nil
}

type listResponse struct {
	TotalEntitiesCount int64          `json:"total_entities_count"`
	Limit              int            `json:"limit"`
	Offset             int            `json:"offset"`
	Filters            map[string]any `json:"filters"`
	EntitiesCount      int            `json:"entities_count"`
	Entities           []Character    `json:"entities"`
}

// QueryCharacters is GET /characters/query: the caller's characters by name, and the ones they may edit
// (without levels).
func (h *CharacterRoutes) QueryCharacters(w http.ResponseWriter, r *http.Request, p api.QueryCharactersParams) {
	ctx := r.Context()
	userID, err := h.users.CurrentUserID(ctx)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	limit, offset := 100, 0
	if p.Limit != nil {
		limit = *p.Limit
	}
	if p.Offset != nil {
		offset = *p.Offset
	}
	if limit < 0 || offset < 0 {
		httpx.WriteError(w, r, httpx.Unprocessable("limit and offset can't be negative"))
		return
	}
	q := db.New(h.replica)
	rows, err := q.ListCharacters(ctx, db.ListCharactersParams{UserID: userID, MaxRows: int32(limit), SkipRows: int32(offset)})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	out := listResponse{Limit: limit, Offset: offset, Filters: map[string]any{}, Entities: make([]Character, len(rows)), EntitiesCount: len(rows)}
	for i, row := range rows {
		ruleSet, from, err := effectiveRules(ctx, q, row.DndCharacter, row.CampaignID)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		out.Entities[i] = toCharacter(row.DndCharacter, row.CampaignID, ruleSet, from)
		owner := row.DndCharacter.OwnerID == userID
		out.Entities[i].Viewer = &Viewer{Owner: owner, Editor: !owner}
		out.TotalEntitiesCount = row.Total
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// ReadCharacter is GET /characters/{entity_id}, with its planned levels.
func (h *CharacterRoutes) ReadCharacter(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	userID, err := h.users.CurrentUserID(ctx)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	q := db.New(h.replica)
	who, err := requireCharacter(ctx, q, id, userID, access.ViewSheet)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	out, err := h.load(ctx, q, id)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	out.Viewer = viewerOf(who)
	httpx.WriteJSON(w, http.StatusOK, out)
}

// CreateCharacter is POST /characters: for a campaign (which supplies the rules) or with its own
// rules. Accepts a client-made id, so an offline create can be replayed.
// The Op-Id header is read from the request (the generated params carry it too).
func (h *CharacterRoutes) CreateCharacter(w http.ResponseWriter, r *http.Request, _ api.CreateCharacterParams) {
	ctx := r.Context()
	out, err := h.create(ctx, r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *CharacterRoutes) create(ctx context.Context, r *http.Request) (Detail, error) {
	userID, err := h.users.CurrentUserID(ctx)
	if err != nil {
		return Detail{}, err
	}
	f, err := readFields(r, "id", "name", "campaign_id", "rules", "current_level", "currency", "details")
	if err != nil {
		return Detail{}, err
	}
	var name string
	if present, err := f.decode("name", &name, false); err != nil {
		return Detail{}, err
	} else if name = strings.TrimSpace(name); !present || name == "" {
		return Detail{}, httpx.Unprocessable("name: field required")
	}
	var id, campaignID *uuid.UUID
	if _, err := f.decode("id", &id, true); err != nil {
		return Detail{}, err
	}
	if _, err := f.decode("campaign_id", &campaignID, true); err != nil {
		return Detail{}, err
	}
	level := int32(1)
	if _, err := f.decode("current_level", &level, false); err != nil {
		return Detail{}, err
	}
	if err := checkLevel("current_level", level); err != nil {
		return Detail{}, err
	}
	currency, err := f.object("currency", []byte(`{"cp":0,"sp":0,"ep":0,"gp":0,"pp":0}`))
	if err != nil {
		return Detail{}, err
	}
	details, err := f.object("details", []byte(`{}`))
	if err != nil {
		return Detail{}, err
	}

	tx, err := h.master.Begin(ctx)
	if err != nil {
		return Detail{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit
	q := db.New(tx)
	if id != nil { // a replayed offline create: answer with what's there, if it's the caller's
		if who, err := requireCharacter(ctx, q, *id, userID, access.EditBuild); err == nil && who.Owner {
			return h.load(ctx, q, *id)
		}
	}
	var ruleSet rules.Rules
	var ownRules []byte
	if campaignID != nil {
		if _, has := f["rules"]; has {
			return Detail{}, httpx.Unprocessable("rules: a character in a campaign uses the campaign's rules")
		}
		if _, err := requireCampaign(ctx, q, *campaignID, userID, access.AddOwnCharacter); err != nil {
			return Detail{}, err
		}
		raw, err := q.CampaignRules(ctx, *campaignID)
		if errors.Is(err, pgx.ErrNoRows) {
			return Detail{}, httpx.NotFound("Campaign %s not found", *campaignID)
		}
		if err != nil {
			return Detail{}, err
		}
		if ruleSet, err = rules.Parse(raw, rules.Default()); err != nil {
			ruleSet = rules.Default()
		}
	} else {
		if ruleSet, err = rules.Parse(f["rules"], rules.Default()); err != nil {
			return Detail{}, httpx.Unprocessable("%v", err)
		}
		ownRules, _ = json.Marshal(ruleSet)
	}
	baseScores := []byte(`{}`)
	if ruleSet.AbilityScoreDefault == "point_buy" {
		baseScores = []byte(`{"str":8,"dex":8,"con":8,"int":8,"wis":8,"cha":8}`)
	}
	newID, err := q.CreateCharacter(ctx, db.CreateCharacterParams{ID: id, OwnerID: userID, Name: name, CurrentLevel: level,
		Rules: ownRules, AbilityMethod: ruleSet.AbilityScoreDefault, BaseScores: baseScores, Currency: currency, Details: details})
	if err != nil {
		return Detail{}, constraintError(err)
	}
	if campaignID != nil {
		if err := q.LinkCampaign(ctx, db.LinkCampaignParams{CampaignID: *campaignID, CharacterID: newID, UserID: &userID}); err != nil {
			return Detail{}, err
		}
	}
	opID, err := headerUUID(r, "Op-Id")
	if err != nil {
		return Detail{}, err
	}
	if err := logChange(ctx, q, newID, userID, opID, change{action: "character.create", after: map[string]any{"name": name, "campaign_id": campaignID}}); err != nil {
		return Detail{}, err
	}
	out, err := h.load(ctx, q, newID)
	if err != nil {
		return Detail{}, err
	}
	out.Viewer = &Viewer{Owner: true, CanEdit: true, CanManage: true}
	return out, tx.Commit(ctx)
}

// UpdateCharacter is PATCH /characters/{entity_id}: name, current_level, currency, details, rules
// (merged into its own; a campaign's characters use the campaign's), play (its own, merged; used with no
// campaign), and class_id (changes the class on every planned level; single class until multiclassing).
func (h *CharacterRoutes) UpdateCharacter(w http.ResponseWriter, r *http.Request, id api.EntityId, _ api.UpdateCharacterParams) {
	f, err := readFields(r, "name", "current_level", "currency", "details", "rules", "play", "class_id")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.write(w, r, id, access.EditBuild, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		row, err := q.GetCharacter(ctx, id)
		if err != nil {
			return change{}, err
		}
		c := row.DndCharacter
		before := map[string]any{}
		after := map[string]any{}
		name := c.Name
		if present, err := f.decode("name", &name, false); err != nil {
			return change{}, err
		} else if present {
			if name = strings.TrimSpace(name); name == "" {
				return change{}, httpx.Unprocessable("name can't be empty")
			}
			before["name"], after["name"] = c.Name, name
		}
		level := c.CurrentLevel
		if present, err := f.decode("current_level", &level, false); err != nil {
			return change{}, err
		} else if present {
			if err := checkLevel("current_level", level); err != nil {
				return change{}, err
			}
			before["current_level"], after["current_level"] = c.CurrentLevel, level
		}
		currency, err := f.object("currency", c.Currency)
		if err != nil {
			return change{}, err
		}
		details, err := f.object("details", c.Details)
		if err != nil {
			return change{}, err
		}
		for _, key := range []string{"currency", "details"} {
			if _, ok := f[key]; ok {
				after[key] = f[key]
			}
		}
		ownRules := c.Rules
		if raw, has := f["rules"]; has {
			if row.CampaignID != uuid.Nil {
				return change{}, httpx.Unprocessable("rules: a character in a campaign uses the campaign's rules")
			}
			base, parseErr := rules.Parse(c.Rules, rules.Default())
			if parseErr != nil {
				base = rules.Default()
			}
			merged, err := rules.Parse(raw, base)
			if err != nil {
				return change{}, httpx.Unprocessable("%v", err)
			}
			ownRules, _ = json.Marshal(merged)
			before["rules"], after["rules"] = json.RawMessage(c.Rules), json.RawMessage(ownRules)
		}
		play, err := playSettings(f, c.Play)
		if err != nil {
			return change{}, err
		}
		if _, ok := f["play"]; ok {
			before["play"], after["play"] = json.RawMessage(c.Play), json.RawMessage(play)
		}
		if err := q.UpdateCharacter(ctx, db.UpdateCharacterParams{ID: id, UserID: &userID, Name: name, CurrentLevel: level,
			Rules: ownRules, Currency: currency, Details: details, Play: play}); err != nil {
			return change{}, err
		}
		var classID uuid.UUID
		if present, err := f.decode("class_id", &classID, false); err != nil {
			return change{}, err
		} else if present {
			ruleSet, _, err := effectiveRules(ctx, q, c, row.CampaignID)
			if err != nil {
				return change{}, err
			}
			if err := checkClass(ctx, q, ruleSet, classID); err != nil {
				return change{}, err
			}
			if err := q.SetClassOnAllLevels(ctx, db.SetClassOnAllLevelsParams{CharacterID: id, ClassID: classID, UserID: &userID}); err != nil {
				return change{}, err
			}
			after["class_id"] = classID
		}
		return change{action: "character.update", entity: "character", entityID: &c.ID, before: before, after: after}, nil
	})
}

// playSettings is character.play after a write: current's, with what the write sets (only dice: app or players).
func playSettings(f fields, current []byte) ([]byte, error) {
	var patch map[string]json.RawMessage
	present, err := f.decode("play", &patch, false)
	if err != nil || !present {
		return current, err
	}
	if patch == nil {
		return nil, httpx.Unprocessable("play must be an object")
	}
	play := Play{Dice: access.CharacterPlay(current).Dice}
	for key, raw := range patch {
		if key != "dice" {
			return nil, httpx.Unprocessable("play.%s: only dice", key)
		}
		if json.Unmarshal(raw, &play.Dice) != nil || (play.Dice != access.DiceApp && play.Dice != access.DicePlayers) {
			return nil, httpx.Unprocessable("play.dice: app or players")
		}
	}
	return json.Marshal(play)
}

// checkClass refuses a class the rules don't offer, or one deleted from the catalog.
func checkClass(ctx context.Context, q *db.Queries, ruleSet rules.Rules, classID uuid.UUID) error {
	k, err := q.ClassForRules(ctx, db.ClassForRulesParams{ID: classID, BaseEdition: int32(ruleSet.Edition)})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && k.Deleted) {
		return httpx.Unprocessable("class_id: class %s not found", classID)
	}
	if err != nil {
		return err
	}
	ok, why := ruleSet.Allows(rules.Entry{Category: "class", Year: int(k.DndVersionYear), UnearthedArcana: k.IsUnearthedArcana,
		SourceSlug: k.SourceSlug, BaseEditionHasIt: k.BaseHasVersion})
	if !ok {
		return httpx.Unprocessable("class_id: %s", why)
	}
	return nil
}

// DeleteCharacter is DELETE /characters/{entity_id}: a soft delete, by its owner. Returns the id. Its
// tokens leave open tables (they stay in the database, hidden).
func (h *CharacterRoutes) DeleteCharacter(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	events, err := func() ([]tabletop.Event, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return nil, err
		}
		tx, err := h.master.Begin(ctx)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit
		q := db.New(tx)
		who, err := requireCharacter(ctx, q, id, userID, access.DeleteCharacter)
		if err != nil {
			return nil, err
		}
		var events []tabletop.Event
		if who.CampaignID != nil {
			if events, err = h.table.CharacterDeleted(ctx, tx, *who.CampaignID, id, userID); err != nil {
				return nil, err
			}
		}
		if _, err := q.DeleteCharacter(ctx, db.DeleteCharacterParams{ID: id, OwnerID: &userID}); err != nil {
			return nil, err
		}
		return events, tx.Commit(ctx)
	}()
	if errors.Is(err, pgx.ErrNoRows) {
		err = notFound(id)
	}
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.table.Publish(ctx, events)
	httpx.WriteJSON(w, http.StatusOK, uuid.UUID(id).String())
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}
