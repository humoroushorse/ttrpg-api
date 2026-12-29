package tabletop

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/httpx"
)

// Effects are what's on a character or a marker besides its hit points: the rules' conditions, a
// spell's effect (Bless, Hex), a curse, anything the table wants to track. Each is good, bad or
// neutral, so the token's HUD can color it, and seen by everyone, by the character's player and the
// DMs, or by the DMs only (a curse the cursed don't know about). One a caster's concentration holds up
// names that caster, and goes when the concentration does.

// Effect kinds.
const (
	EffectCondition = "condition"
	EffectSpell     = "spell"
	EffectCustom    = "custom"
)

// Polarities.
const (
	PolarityGood    = "good"
	PolarityBad     = "bad"
	PolarityNeutral = "neutral"
)

// Who sees an effect.
const (
	VisibleAll = "all"
	// the DMs, and whoever may edit the character (or a marker's controlling character)
	VisibleOwner = "owner"
	VisibleDMs   = "dms"
)

// Outside a fight a duration is a label; in one, rounds and minutes get a deadline (clock.go).
var durationUnits = []string{"rounds", "minutes", "hours", "days"}

// maxEffects is how many effects one character or marker may have.
const maxEffects = 30

// Effect is one effect, as stored and sent (to whoever may see it).
type Effect struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Kind string    `json:"kind"`
	// a condition's code (prone, blinded); the rules' name is its name
	Condition string `json:"condition,omitempty"`
	Polarity  string `json:"polarity"`
	// shown first on the token's HUD
	Key bool `json:"key,omitempty"`
	// held up by its source's concentration: on ActiveSpellID, its active spell (none on effects from before
	// 2026-12-27: they go with whatever the source concentrates on)
	Concentration     bool       `json:"concentration,omitempty"`
	ActiveSpellID     *uuid.UUID `json:"active_spell_id,omitempty"`
	SourceCharacterID *uuid.UUID `json:"source_character_id,omitempty"`
	// a spell effect's catalog spell, whose effect atoms (Bless's roll_bonus) change the bearer's rolls; one added by
	// name only shows, and changes nothing
	SpellID *uuid.UUID `json:"spell_id,omitempty"`
	// what the spell's atom has the caster pick: Guidance 2024's skill (stealth)
	Choice string `json:"choice,omitempty"`
	// what the source gives (sheet.GivenBonus.Feature: class:bard:bardic-inspiration); a custom effect's
	Feature    string    `json:"feature,omitempty"`
	Duration   *Duration `json:"duration,omitempty"`
	Deadline   *Deadline `json:"deadline,omitempty"`
	Visibility string    `json:"visibility"`
	AddedBy    uuid.UUID `json:"added_by"`
	AddedAt    string    `json:"added_at"`
}

// Duration is how long an effect lasts, as the spell or the DM says.
type Duration struct {
	Amount int    `json:"amount"`
	Unit   string `json:"unit"`
}

// readDuration reads duration_amount and duration_unit (rounds when left out); nil when there's no amount.
func (f fields) readDuration() (*Duration, error) {
	var amount *int
	if _, err := f.decode("duration_amount", &amount, true); err != nil || amount == nil {
		return nil, err
	}
	unit := "rounds"
	if _, err := f.decode("duration_unit", &unit, false); err != nil {
		return nil, err
	}
	if err := oneOf("duration_unit", unit, durationUnits...); err != nil {
		return nil, err
	}
	if *amount < 1 || *amount > 999 {
		return nil, httpx.Unprocessable("duration_amount must be 1 to 999")
	}
	return &Duration{Amount: *amount, Unit: unit}, nil
}

// conditionPolarity: the rules' conditions are bad for the one who has them, except being invisible.
func conditionPolarity(code string) string {
	if code == "invisible" {
		return PolarityGood
	}
	return PolarityBad
}

// conditionName is a condition's code as its name: prone → Prone.
func conditionName(code string) string {
	if code == "" {
		return ""
	}
	return strings.ToUpper(code[:1]) + code[1:]
}

func parseEffects(raw []byte) []Effect {
	out := []Effect{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	if out == nil {
		out = []Effect{}
	}
	return out
}

func effectsJSON(list []Effect) []byte {
	if list == nil {
		list = []Effect{}
	}
	raw, _ := json.Marshal(list)
	return raw
}

// featureKey is a sheet source's slot: class:bard:bardic-inspiration, feat:tough.
var featureKey = regexp.MustCompile(`^[a-z]+(:[a-z0-9-]+)+$`)

// readEffect is effect.add's effect: checked, with its id and who added it.
func (f fields) readEffect(dm bool, by uuid.UUID, known map[uuid.UUID]bool) (Effect, error) {
	e := Effect{ID: uuid.New(), Kind: EffectCustom, Visibility: VisibleAll, AddedBy: by,
		AddedAt: httpx.Timestamp(time.Now())}
	if _, err := f.decode("effect_kind", &e.Kind, false); err != nil {
		return e, err
	}
	if err := oneOf("effect_kind", e.Kind, EffectCondition, EffectSpell, EffectCustom); err != nil {
		return e, err
	}
	if e.Kind == EffectCondition {
		if present, err := f.decode("condition", &e.Condition, false); err != nil || !present {
			return e, firstErr(err, httpx.Unprocessable("condition: field required for a condition"))
		}
		if !slices.Contains(Conditions, e.Condition) {
			return e, httpx.Unprocessable("condition must be one of %s", strings.Join(Conditions, ", "))
		}
		e.Name, e.Polarity = conditionName(e.Condition), conditionPolarity(e.Condition)
	} else {
		name, present, err := f.text("name", 60, false, false)
		if err != nil || !present {
			return e, firstErr(err, httpx.Unprocessable("name: field required"))
		}
		e.Name, e.Polarity = *name, PolarityNeutral
	}
	if _, err := f.decode("polarity", &e.Polarity, false); err != nil {
		return e, err
	}
	if err := oneOf("polarity", e.Polarity, PolarityGood, PolarityBad, PolarityNeutral); err != nil {
		return e, err
	}
	for _, flag := range []struct {
		key string
		dst *bool
	}{{"key", &e.Key}, {"concentration", &e.Concentration}} {
		if _, err := f.decode(flag.key, flag.dst, false); err != nil {
			return e, err
		}
	}
	if _, err := f.decode("source_character_id", &e.SourceCharacterID, true); err != nil {
		return e, err
	}
	if _, err := f.decode("spell_id", &e.SpellID, true); err != nil {
		return e, err
	}
	if e.SpellID != nil && e.Kind != EffectSpell {
		return e, httpx.Unprocessable("spell_id: only a spell effect has one")
	}
	if choice, present, err := f.text("choice", 40, false, false); err != nil {
		return e, err
	} else if present {
		if e.SpellID == nil {
			return e, httpx.Unprocessable("choice: what a spell's rules ask to pick, so it needs spell_id")
		}
		e.Choice = *choice
	}
	if _, err := f.decode("feature", &e.Feature, false); err != nil {
		return e, err
	}
	if e.Feature != "" {
		switch {
		case e.Kind != EffectCustom:
			return e, httpx.Unprocessable("feature: only a custom effect has one")
		case e.SourceCharacterID == nil:
			return e, httpx.Unprocessable("feature: needs the source_character_id that gives it")
		case len(e.Feature) > 120 || !featureKey.MatchString(e.Feature):
			return e, httpx.Unprocessable("feature: a feature's key, as class:bard:bardic-inspiration")
		}
	}
	if e.SourceCharacterID != nil && !known[*e.SourceCharacterID] {
		return e, httpx.Unprocessable("source_character_id: not a character in this campaign")
	}
	if e.Concentration && e.SourceCharacterID == nil {
		return e, httpx.Unprocessable("concentration: needs the source_character_id whose concentration holds it up")
	}
	duration, err := f.readDuration()
	if err != nil {
		return e, err
	}
	e.Duration = duration
	if _, err := f.decode("visibility", &e.Visibility, false); err != nil {
		return e, err
	}
	if err := oneOf("visibility", e.Visibility, VisibleAll, VisibleOwner, VisibleDMs); err != nil {
		return e, err
	}
	if e.Visibility == VisibleDMs && !dm {
		return e, httpx.Forbidden("only the campaign's DMs can add an effect only they see")
	}
	return e, nil
}

// withEffect adds e. The same effect from two sources is two effects, so each ends or is removed on its
// own; addEffect refuses one from the same source first.
func withEffect(list []Effect, e Effect) ([]Effect, error) {
	if len(list) >= maxEffects {
		return list, httpx.Conflict("it already has %d effects, the most it can have", len(list))
	}
	return append(slices.Clone(list), e), nil
}

// repeated is the effect in list that e repeats, among those seen: the same condition, or a spell or other
// effect of the same name, from the same source (or both from none). Nil when there's none.
func repeated(list []Effect, e Effect, seen func(Effect) bool) *Effect {
	for i, x := range list {
		same := x.Kind == EffectCondition && e.Kind == EffectCondition && x.Condition == e.Condition
		if x.Kind != EffectCondition && e.Kind != EffectCondition {
			same = strings.EqualFold(x.Name, e.Name)
		}
		if same && sameSource(x.SourceCharacterID, e.SourceCharacterID) && seen(x) {
			return &list[i]
		}
	}
	return nil
}

func sameSource(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// withoutEffect removes the effect with the id; false when there's none.
func withoutEffect(list []Effect, id uuid.UUID) ([]Effect, *Effect) {
	i := slices.IndexFunc(list, func(x Effect) bool { return x.ID == id })
	if i < 0 {
		return list, nil
	}
	removed := list[i]
	return slices.Delete(slices.Clone(list), i, i+1), &removed
}

// heldBy reports whether e is held up by source's concentration, but for one on the active spell keep (the caster's
// concentration going on); nil keep: any.
func heldBy(e Effect, source uuid.UUID, keep *uuid.UUID) bool {
	if !e.Concentration || e.SourceCharacterID == nil || *e.SourceCharacterID != source {
		return false
	}
	return keep == nil || (e.ActiveSpellID != nil && *e.ActiveSpellID != *keep)
}

// joinsConcentration: an effect of the spell the caster concentrates on (its active spell's spell and name) joins
// it, as Bless on a third token does; the same catalog spell when both have one, else the same name.
func joinsConcentration(spellID *uuid.UUID, spellName string, e Effect) bool {
	if spellID != nil && e.SpellID != nil {
		return *spellID == *e.SpellID
	}
	return strings.EqualFold(spellName, e.Name)
}
