package tabletop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/humoroushorse/go_dnd/internal/rules"
)

// The action lists beyond the standard actions and spells (docs/vtt/lld-dnd.md, "Actions and movement on a turn"):
// a character's attacks as its sheet has them, and its features whose text names what they take ("as a Bonus
// Action", "take a Magic action", "as a Reaction"); a monster's actions, bonus actions and reactions from its stat
// block. Taking one marks what it takes on the turn.

// The codes action.take takes besides the standard actions.
const (
	// a feature, or a monster's action, by its entry's key
	ActionFeature = "feature"
)

// CharacterFeature is a feature the character has, with its text.
type CharacterFeature struct {
	Name   string
	Source string
	Text   string
}

// CharacterAttack is an attack as the sheet works it out.
type CharacterAttack struct {
	// item:<id> or unarmed
	Key       string
	Name      string
	Kind      string
	Bonus     int
	Damage    string
	Versatile string
	Range     string
}

// costs: the phrases that say what a feature takes, in either edition's wording, by what they mean
var costs = []struct {
	uses    string
	phrases []string
}{
	{UsesReaction, []string{"as a reaction", "use your reaction", "take a reaction", "your reaction to"}},
	{UsesBonusAction, []string{"as a bonus action", "use a bonus action", "take a bonus action", "bonus action to"}},
	{UsesAction, []string{"as a magic action", "take a magic action", "take the magic action", "as an action",
		"use your action", "use an action", "as a utilize action"}},
}

// featureUses is what a feature's text says it takes: the first such phrase in it; false when it names none.
func featureUses(text string) (string, bool) {
	lower := strings.ToLower(text)
	best, at := "", -1
	for _, c := range costs {
		for _, phrase := range c.phrases {
			if i := strings.Index(lower, phrase); i >= 0 && (at < 0 || i < at) {
				best, at = c.uses, i
			}
		}
	}
	return best, at >= 0
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugOf(name string) string {
	s := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

var markup = regexp.MustCompile(`[*_]+|\{@\w+ ([^|}]*)[^}]*\}`)

// firstSentence: a feature's text up to its first full stop, without its markdown, at most about 200 characters.
func firstSentence(text string) string {
	plain := strings.TrimSpace(markup.ReplaceAllString(text, "$1"))
	if i := strings.Index(plain, ". "); i >= 0 {
		plain = plain[:i+1]
	}
	if len(plain) > 200 {
		plain = strings.TrimSpace(plain[:197]) + "…"
	}
	return plain
}

// grantedActionUses is a granted action's cost as an entry's: bonus → bonus_action; special and the rest → other.
func grantedActionUses(action string) string {
	switch action {
	case "action":
		return UsesAction
	case "bonus", "bonus_action":
		return UsesBonusAction
	case "reaction":
		return UsesReaction
	}
	return UsesOther
}

// standardEntries: the edition's standard actions, and those features give at another cost (Cunning Action's as
// bonus actions); a granted action with none of them is its text, under other (Alert's Initiative Swap).
func standardEntries(edition int, granted []GrantedAction) []ActionEntry {
	var out []ActionEntry
	seen := map[string]bool{}
	add := func(e ActionEntry) {
		if !seen[e.Key] {
			seen[e.Key] = true
			out = append(out, e)
		}
	}
	for _, a := range standardActions[edition] {
		add(ActionEntry{Key: UsesAction + ":" + a.code, Code: a.code, Name: a.name, Uses: UsesAction, Kind: "standard"})
	}
	for _, g := range granted {
		uses := grantedActionUses(g.Action)
		for _, code := range g.Actions {
			for _, a := range standardActions[edition] {
				if a.code == code {
					add(ActionEntry{Key: uses + ":" + a.code, Code: a.code, Name: a.name, Uses: uses, Kind: "standard",
						Source: g.Source})
				}
			}
		}
		if len(g.Actions) == 0 && g.Text != "" {
			name, detail, found := strings.Cut(g.Text, ": ")
			if !found {
				name, detail = g.Source, g.Text
			}
			add(ActionEntry{Key: "granted:" + slugOf(name), Code: ActionFeature, Name: name, Uses: uses, Kind: "feature",
				Detail: detail, Source: g.Source})
		}
	}
	return out
}

// attackEntries: each attack the sheet has, taken with the Attack action.
func attackEntries(attacks []CharacterAttack) []ActionEntry {
	out := make([]ActionEntry, 0, len(attacks))
	for _, a := range attacks {
		detail := fmt.Sprintf("%+d to hit, %s", a.Bonus, a.Damage)
		if a.Versatile != "" {
			detail += fmt.Sprintf(" (%s two-handed)", a.Versatile)
		}
		if a.Range != "" {
			detail += fmt.Sprintf(", range %s ft", a.Range)
		}
		out = append(out, ActionEntry{Key: "attack:" + a.Key, Code: "attack", Name: a.Name, Uses: UsesAction,
			Kind: "attack", Detail: detail, Attack: a.Key})
	}
	return out
}

// featureEntries: the features (kind feature) or feats (kind feat) whose text names what they take, or that have
// limited uses (under other), once each, with their limited uses' keys (limited, by entry key). A feature that grants
// standard actions (Cunning Action) is those actions instead.
func featureEntries(kind string, features []CharacterFeature, limited map[string]string, granted []GrantedAction) []ActionEntry {
	var out []ActionEntry
	seen := map[string]bool{}
	for _, g := range granted {
		if len(g.Actions) > 0 {
			seen[kind+":"+slugOf(g.Source)] = true
		}
	}
	for _, f := range features {
		key := kind + ":" + slugOf(f.Name)
		uses, ok := featureUses(f.Text)
		if !ok && limited[key] != "" {
			uses, ok = UsesOther, true
		}
		if !ok || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ActionEntry{Key: key, Code: ActionFeature, Name: f.Name, Uses: uses, Kind: kind,
			Detail: firstSentence(f.Text), Source: f.Source, LimitedKey: limited[key]})
	}
	return out
}

// statBlockActions is a monster's actions, bonus actions and reactions.
type statBlockActions struct {
	Actions      []statBlockEntry `json:"actions"`
	BonusActions []statBlockEntry `json:"bonus_actions"`
	Reactions    []statBlockEntry `json:"reactions"`
}

type statBlockEntry struct {
	Name string `json:"name"`
	Text string `json:"description_markdown"`
}

// monsterEntries: a stat block's actions, bonus actions and reactions, in its order.
func monsterEntries(raw []byte) []ActionEntry {
	var block statBlockActions
	if json.Unmarshal(raw, &block) != nil {
		return nil
	}
	var out []ActionEntry
	for _, part := range []struct {
		uses    string
		entries []statBlockEntry
	}{{UsesAction, block.Actions}, {UsesBonusAction, block.BonusActions}, {UsesReaction, block.Reactions}} {
		for _, e := range part.entries {
			if e.Name == "" {
				continue
			}
			out = append(out, ActionEntry{Key: "feature:" + slugOf(e.Name), Code: ActionFeature, Name: e.Name,
				Uses: part.uses, Kind: "feature", Detail: firstSentence(e.Text), Source: "Stat block"})
		}
	}
	return out
}

// ReadVttTokenActions is GET /vtt/campaigns/{entity_id}/tokens/{token_id}/actions: what a marker can do, the
// standard actions and its catalog monster's, for the DMs and whoever plays it (a summon's controller's player).
func (h *TableRoutes) ReadVttTokenActions(w http.ResponseWriter, r *http.Request, id api.EntityId, tokenID uuid.UUID) {
	ctx := r.Context()
	out, err := func() (characterActions, error) {
		q := db.New(h.replica)
		viewer, err := h.characterViewer(ctx, q, id, nil)
		if err != nil {
			return characterActions{}, err
		}
		tok, err := q.Token(ctx, db.TokenParams{ID: tokenID, CampaignID: id})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && tok.CharacterID != nil) {
			return characterActions{}, httpx.NotFound("Marker %s not found", tokenID)
		}
		if err != nil {
			return characterActions{}, err
		}
		if !viewer.DM() && (tok.ControllerCharacterID == nil || !viewer.Editable[*tok.ControllerCharacterID]) {
			return characterActions{}, httpx.Forbidden("only the campaign's DMs and whoever plays it see its actions")
		}
		return markerActions(ctx, q, id, tok)
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func markerActions(ctx context.Context, q *db.Queries, campaignID uuid.UUID, tok db.DndVttSceneToken) (characterActions, error) {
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
	tokenID := tok.ID
	out := characterActions{TokenID: &tokenID, Edition: edition, Actions: standardEntries(edition, nil),
		LimitedUses: []LimitedUse{}, Spells: []SpellEntry{}}
	if tok.MonsterID == nil {
		return out, nil
	}
	block, err := q.MonsterActions(ctx, *tok.MonsterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return characterActions{}, err
	}
	out.Actions = append(out.Actions, monsterEntries(block)...)
	return out, nil
}
