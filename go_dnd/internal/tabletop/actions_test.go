package tabletop

import (
	"errors"
	"slices"
	"testing"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

func codeOf(err error) string {
	var answer *httpx.Error
	if !errors.As(err, &answer) {
		return ""
	}
	return answer.Code
}

func TestCastingUses(t *testing.T) {
	for cost, want := range map[string]string{"action": UsesAction, "bonus_action": UsesBonusAction,
		"reaction": UsesReaction, "minute": UsesLonger, "hour": UsesLonger, "special": UsesAction} {
		if got := castingUses(ptr(cost)); got != want {
			t.Errorf("%s takes %s, got %s", cost, want, got)
		}
	}
	if castingUses(nil) != UsesAction {
		t.Error("a casting time the data doesn't name is an action")
	}
}

func TestSpellEntry(t *testing.T) {
	row := db.TableSpellsRow{Name: "Identify", Level: 1, ActivationCost: ptr("minute"), ActivationAmount: ptr(int32(1)),
		IsRitual: true, DurationKind: ptr("instantaneous"), Sustain: nil}
	e := spellEntry(row, true, false, nil, "spell:x")
	if e.Uses != UsesLonger || e.CastingUnit != "minute" || e.CastingAmount != 1 || !e.Ritual || e.Concentration {
		t.Errorf("Identify takes a minute, a ritual: %+v", e)
	}
	if e.AreaShapes == nil {
		t.Error("no shapes is an empty list")
	}
	guardians := db.TableSpellsRow{Name: "Spirit Guardians", Level: 3, ActivationCost: ptr("action"),
		Sustain: ptr("concentration"), DurationAmount: ptr(int32(10)), DurationUnit: ptr("minute"),
		AreaShapes: []string{"emanation"}}
	if e := spellEntry(guardians, false, true, nil, "spell:y"); !e.Concentration || e.Duration == nil ||
		e.Duration.Unit != "minutes" || e.CastingUnit != "" || !e.Favorite || e.Yours {
		t.Errorf("Spirit Guardians, concentration, 10 minutes: %+v", e)
	}
}

func TestActionKeys(t *testing.T) {
	for key, want := range map[string]bool{
		"action:dash":       true,
		"bonus_action:hide": true,
		"spell:00000000-0000-0000-0000-0000000000e2": true,
		"reaction:shield":   false,
		"action:Dash":       false,
		"spell:fireball":    false,
		"action:dash; drop": false,
	} {
		if actionKey.MatchString(key) != want {
			t.Errorf("%q is a key: %v", key, !want)
		}
	}
	if !knownAction("study") || !knownAction("use_an_object") || knownAction("fly") {
		t.Error("the standard actions of both editions, nothing else")
	}
}

func TestTurnUseOf(t *testing.T) {
	cb := db.DndVttCombatant{ActionUsed: true, MovementUsed: 15, MovementExtra: 30, Speed: ptr(int32(30))}
	if u := turnUseOf(cb); !u.ActionUsed || u.BonusActionUsed || u.MovementUsed != 15 || *u.Speed != 30 {
		t.Errorf("what it used this turn: %+v", u)
	}
}

func TestFeatureUses(t *testing.T) {
	cases := map[string]string{
		"You can take the Magic action to channel divine energy.":                              UsesAction,
		"As a Bonus Action, you can enter a Rage.":                                             UsesBonusAction,
		"When a creature you can see hits you, you can use your reaction to halve the damage.": UsesReaction,
		"You can take a Bonus Action to Dash. Later, as a Reaction, you can dodge.":            UsesBonusAction,
		"As an action, you can touch a creature (2014).":                                       UsesAction,
	}
	for text, want := range cases {
		if got, ok := featureUses(text); !ok || got != want {
			t.Errorf("%q takes %s, got %s %v", text, want, got, ok)
		}
	}
	if _, ok := featureUses("You gain proficiency with heavy armor."); ok {
		t.Error("a feature that takes nothing isn't listed")
	}
}

func TestFeatureAndAttackEntries(t *testing.T) {
	features := []CharacterFeature{
		{Name: "Rage", Source: "Barbarian", Text: "*As a Bonus Action*, you can enter a Rage. It lasts 10 minutes."},
		{Name: "Rage", Source: "Barbarian", Text: "As a Bonus Action, you can enter a Rage."},
		{Name: "Cunning Action", Source: "Rogue", Text: "you can take one of the following actions as a Bonus Action"},
		{Name: "Unarmored Defense", Source: "Barbarian", Text: "Your AC equals 10 plus your Dexterity."},
	}
	cunningAction := []GrantedAction{{Source: "Cunning Action", Action: "bonus", Actions: []string{ActionDash, ActionDisengage, "hide"}}}
	got := featureEntries("feature", features, nil, cunningAction)
	if len(got) != 1 || got[0].Key != "feature:rage" || got[0].Uses != UsesBonusAction || got[0].Detail != "As a Bonus Action, you can enter a Rage." {
		t.Errorf("Rage once, its first sentence without markdown; Cunning Action is the standard ones: %+v", got)
	}
	alert := GrantedAction{Source: "Alert", Action: "special", Text: "Initiative Swap: swap your Initiative with a willing ally's."}
	entries := standardEntries(2024, append(cunningAction, alert))
	var bonus, other []string
	for _, e := range entries {
		switch e.Uses {
		case UsesBonusAction:
			bonus = append(bonus, e.Name)
		case UsesOther:
			other = append(other, e.Name+": "+e.Detail)
		}
	}
	if !slices.Equal(bonus, []string{"Dash", "Disengage", "Hide"}) {
		t.Errorf("Cunning Action's bonus actions %v", bonus)
	}
	if !slices.Equal(other, []string{"Initiative Swap: swap your Initiative with a willing ally's."}) {
		t.Errorf("Alert's line %v", other)
	}
	sword := "item:0b5a7c1e-2d3f-4a5b-8c6d-7e8f9a0b1c2d"
	attacks := attackEntries([]CharacterAttack{{Key: sword, Name: "Longsword", Bonus: 5, Damage: "1d8+3 Slashing", Versatile: "1d10+3"}})
	if len(attacks) != 1 || attacks[0].Key != "attack:"+sword || attacks[0].Attack != sword ||
		attacks[0].Detail != "+5 to hit, 1d8+3 Slashing (1d10+3 two-handed)" {
		t.Errorf("an attack with its numbers, by its sheet key: %+v", attacks)
	}
	for _, key := range []string{"feature:rage", "attack:" + sword, "attack:unarmed", "feature:channel-divinity-turn-undead"} {
		if !actionKey.MatchString(key) {
			t.Errorf("%s is a key", key)
		}
	}
	if actionKey.MatchString("attack:longsword") {
		t.Error("an attack is keyed by its sheet key, not its name")
	}
}

func TestMonsterEntries(t *testing.T) {
	raw := []byte(`{"actions": [{"name": "Scimitar", "description_markdown": "*Melee Attack Roll:* +4, reach 5 ft. *Hit:* 5."}],
		"bonus_actions": [{"name": "Nimble Escape", "description_markdown": "The goblin takes the Disengage or Hide action."}],
		"reactions": null}`)
	got := monsterEntries(raw)
	if len(got) != 2 || got[0].Name != "Scimitar" || got[0].Uses != UsesAction || got[1].Uses != UsesBonusAction ||
		got[0].Detail != "Melee Attack Roll: +4, reach 5 ft." {
		t.Errorf("its actions then bonus actions, each a sentence: %+v", got)
	}
}

func TestDescribeStandardActions(t *testing.T) {
	rules := map[string]string{"dash": "<p>When you take the Dash action, you gain extra movement. It lasts the turn.</p>"}
	got := describe(standardEntries(2024, nil), 2024, rules)
	dash := got[1]
	if dash.Code != ActionDash || dash.Detail != "When you take the Dash action, you gain extra movement." || dash.RulesHTML == "" {
		t.Errorf("2024: the glossary's first sentence and its text: %+v", dash)
	}
	old := describe(standardEntries(2014, nil), 2014, rules)
	for _, e := range old {
		if e.Detail == "" || e.RulesHTML != "" {
			t.Errorf("2014: a line of our own for each, no glossary text: %+v", e)
		}
	}
}
