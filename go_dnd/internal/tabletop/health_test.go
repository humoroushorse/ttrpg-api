package tabletop

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
)

func i32(n int32) *int32 { return &n }
func i16(n int16) *int16 { return &n }

func TestHitPointRules(t *testing.T) {
	full := emptyPlay()
	// temporary hit points go first; damage stops at 0
	s, err := full.apply(change{temp: i32(5)}, 20, 2024)
	if err != nil || s.Current != nil || *s.Max != 20 || s.Temp != 5 || s.cue() != CueHealthy {
		t.Fatalf("5 temporary hit points at full: %+v, %v", s, err)
	}
	s, _ = s.apply(change{damage: i32(8)}, 20, 2024)
	if *s.Current != 17 || s.Temp != 0 || s.cue() != CueWounded {
		t.Errorf("8 damage takes the 5 temporary first, then 3: %d hp, %d temp, %s", *s.Current, s.Temp, s.cue())
	}
	s, _ = s.apply(change{damage: i32(7)}, 20, 2024)
	if *s.Current != 10 || s.cue() != CueBloodied {
		t.Errorf("at half it's bloodied: %d, %s", *s.Current, s.cue())
	}
	// dropping to 0 starts the death saves over; damage while down is a failure; healing ends them
	s.DeathSuccesses = 2
	s, _ = s.apply(change{damage: i32(15)}, 20, 2024)
	if *s.Current != 0 || s.cue() != CueDown || s.DeathSuccesses != 0 {
		t.Errorf("damage stops at 0 and the saves start over: %d, %s, %d", *s.Current, s.cue(), s.DeathSuccesses)
	}
	s, _ = s.apply(change{successes: i16(1)}, 20, 2024)
	s, _ = s.apply(change{damage: i32(3)}, 20, 2024)
	if s.DeathFailures != 1 || s.DeathSuccesses != 1 {
		t.Errorf("damage at 0 is a failure: %d failures, %d successes", s.DeathFailures, s.DeathSuccesses)
	}
	// healing stops at the maximum, and full is stored as null so a level up keeps it full
	s, _ = s.apply(change{heal: i32(100)}, 20, 2024)
	if s.Current != nil || *s.hp() != 20 || s.DeathFailures != 0 {
		t.Errorf("healed past the maximum, the saves gone: %v, %d", s.Current, s.DeathFailures)
	}
	if s, _ = s.apply(change{}, 27, 2024); *s.hp() != 27 {
		t.Errorf("full after a level up: %d", *s.hp())
	}
	if s, _ = full.apply(change{setCurrent: true, current: i32(99)}, 20, 2024); s.Current != nil {
		t.Errorf("hp_current over the maximum is full: %v", *s.Current)
	}
	if _, err := full.apply(change{damage: i32(-3)}, 20, 2024); err == nil {
		t.Error("negative damage should be refused")
	}
}

func TestDeathSaveRules(t *testing.T) {
	down, err := emptyPlay().apply(change{damage: i32(25)}, 20, 2024)
	if err != nil || !down.dying() || down.DeathFailures != 0 {
		t.Fatalf("25 damage from 20: down and dying, %+v %v", down, err)
	}
	if s, _ := down.apply(change{damage: i32(3), critical: true}, 20, 2024); s.DeathFailures != 2 {
		t.Errorf("a critical hit at 0 is two failures: %d", s.DeathFailures)
	}
	if s, _ := emptyPlay().apply(change{damage: i32(40)}, 20, 2024); !s.dead() {
		t.Errorf("40 from 20 leaves 20 after 0, the maximum: dead, %+v", s)
	}
	if s, _ := down.apply(change{damage: i32(20)}, 20, 2024); !s.dead() {
		t.Errorf("20 at 0 is the maximum: dead, %+v", s)
	}
	stable, err := down.apply(change{stable: ptr(true)}, 20, 2024)
	if err != nil || !stable.Stable || stable.dying() || stable.DeathSuccesses != 0 {
		t.Fatalf("Stabilize: %+v %v", stable, err)
	}
	if s, _ := down.apply(change{successes: i16(3)}, 20, 2024); !s.Stable || s.DeathSuccesses != 0 {
		t.Errorf("the third success set by hand is stable: %+v", s)
	}
	if s, _ := stable.apply(change{damage: i32(2)}, 20, 2024); s.Stable || s.DeathFailures != 1 {
		t.Errorf("damage while stable: dying again with a failure, %+v", s)
	}
	dead, _ := down.apply(change{failures: i16(3)}, 20, 2024)
	if !dead.dead() {
		t.Fatalf("three failures: dead, %+v", dead)
	}
	if _, err := dead.apply(change{heal: i32(5)}, 20, 2024); err == nil {
		t.Error("healing the dead: want a refusal (Revive)")
	}
	if _, err := dead.apply(change{stable: ptr(true)}, 20, 2024); err == nil {
		t.Error("stabilizing the dead: want a refusal")
	}
	if back := dead.revived(20); back.dead() || *back.hp() != 1 || back.DeathFailures != 0 {
		t.Errorf("revived: 1 hit point, saves cleared, %+v", back)
	}
}

func TestConcentrationDC(t *testing.T) {
	bless := "Bless"
	concentrating := emptyPlay()
	concentrating.ConcentratingOn = &bless
	for _, c := range []struct {
		damage  int32
		edition int
		want    int16
	}{{7, 2024, 10}, {25, 2024, 12}, {80, 2024, 30}, {80, 2014, 40}} {
		s, _ := concentrating.apply(change{damage: i32(c.damage)}, 200, c.edition)
		if s.ConcentrationSaveDC == nil || *s.ConcentrationSaveDC != c.want {
			t.Errorf("%d damage (%d): DC %v, want %d", c.damage, c.edition, s.ConcentrationSaveDC, c.want)
		}
	}
	s, _ := concentrating.apply(change{damage: i32(30)}, 200, 2024)
	s, _ = s.apply(change{damage: i32(4)}, 200, 2024)
	if *s.ConcentrationSaveDC != 15 {
		t.Errorf("two hits keep the higher DC: %d", *s.ConcentrationSaveDC)
	}
	withTemp := concentrating
	withTemp.Temp = 10
	if s, _ := withTemp.apply(change{damage: i32(4)}, 200, 2024); s.ConcentrationSaveDC == nil {
		t.Error("damage the temporary hit points take still calls for a save")
	}
	if s, _ := emptyPlay().apply(change{damage: i32(30)}, 200, 2024); s.ConcentrationSaveDC != nil {
		t.Error("no concentration, no save")
	}
}

func TestEffects(t *testing.T) {
	cleric := uuid.New()
	bless := Effect{ID: uuid.New(), Name: "Bless", Kind: EffectSpell, Polarity: PolarityGood, Concentration: true,
		SourceCharacterID: &cleric, Visibility: VisibleAll}
	prone := Effect{ID: uuid.New(), Name: "Prone", Kind: EffectCondition, Condition: "prone", Polarity: PolarityBad, Visibility: VisibleAll}
	list, _ := withEffect([]Effect{}, bless)
	list, _ = withEffect(list, prone)
	everything := func(Effect) bool { return true }
	again := prone
	again.ID = uuid.New()
	if repeated(list, again, everything) == nil {
		t.Error("Prone again with no source repeats the Prone with none")
	}
	if repeated(list, again, func(x Effect) bool { return x.Kind != EffectCondition }) != nil {
		t.Error("a repeat the viewer can't see isn't counted")
	}
	again.SourceCharacterID = &cleric
	if repeated(list, again, everything) != nil {
		t.Error("Prone from the cleric is a second Prone, not a repeat")
	}
	recast := bless
	recast.ID, recast.Name = uuid.New(), "bless"
	if x := repeated(list, recast, everything); x == nil || x.ID != bless.ID {
		t.Error("Bless again from the same cleric repeats it, whatever the case")
	}
	if list, _ = withEffect(list, again); len(list) != 3 {
		t.Errorf("each source's Prone is its own effect: %d effects", len(list))
	}
	list = slices.DeleteFunc(list, func(x Effect) bool { return x.ID == again.ID })
	spell, other := uuid.New(), uuid.New()
	held := bless
	held.ActiveSpellID = &spell
	if !heldBy(held, cleric, nil) || heldBy(held, cleric, &spell) || !heldBy(held, cleric, &other) ||
		heldBy(prone, cleric, nil) {
		t.Error("only Bless is held up by the cleric's concentration, and keeping its active spell keeps it")
	}
	if heldBy(bless, cleric, &other) || !heldBy(bless, cleric, nil) {
		t.Error("an effect from before active spell ids goes only when the whole concentration does")
	}
	if left, removed := withoutEffect(list, bless.ID); removed == nil || len(left) != 1 {
		t.Errorf("removing Bless leaves 1: %v", left)
	}
	if conditionPolarity("invisible") != PolarityGood || conditionPolarity("prone") != PolarityBad {
		t.Error("invisible helps, the other conditions don't")
	}
}

func TestWhoSeesWhatOfPlay(t *testing.T) {
	owner := viewerFor(playerID, access.Player, ptr(tavern), nil) // plays ezmerelda
	other := viewerFor(otherID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)
	curse := Effect{ID: uuid.New(), Name: "Curse of the vampire", Kind: EffectCustom, Polarity: PolarityBad, Visibility: VisibleDMs}
	secret := Effect{ID: uuid.New(), Name: "Doubts", Kind: EffectCustom, Polarity: PolarityBad, Visibility: VisibleOwner}
	prone := Effect{ID: uuid.New(), Name: "Prone", Kind: EffectCondition, Condition: "prone", Polarity: PolarityBad, Visibility: VisibleAll}
	hurt := PlayState{Current: i32(17), Max: i32(20), ArmorClass: i32(16), Effects: []Effect{curse, secret, prone}}

	ezmeraldaSight := func(v *Viewer) Health { return hurt.view(v.sightOf(ptr(ezmerelda), nil)) }
	if h := ezmeraldaSight(dm); len(h.Effects) != 3 || h.Current == nil {
		t.Errorf("the DM sees everything: %+v", h)
	}
	if h := ezmeraldaSight(owner); len(h.Effects) != 2 || h.Current == nil || h.ArmorClass == nil {
		t.Errorf("her player sees her numbers and all but the DM's curse: %+v", h)
	}
	if h := ezmeraldaSight(other); len(h.Effects) != 1 || h.Current != nil || h.ArmorClass != nil || h.Cue != CueWounded {
		t.Errorf("another player sees the cue and prone only (party sheets are summary): %+v", h)
	}

	// another player isn't sent a hit that doesn't change what they see
	worse := hurt
	worse.Current = i32(15)
	hit := event(1, CharacterUpdated, AudienceAll, nil, characterUpdatedPayload{CharacterID: ezmerelda, State: worse, Previous: &hurt})
	if outs, _ := other.Apply(hit); len(outs) != 0 {
		t.Errorf("another player was told of damage that didn't change the cue: %s", sent(t, outs))
	}
	if outs, _ := owner.Apply(hit); len(outs) != 1 || !strings.Contains(sent(t, outs), `"hp_current":15`) {
		t.Errorf("her player gets every change: %s", sent(t, outs))
	}
	// nor a change to an effect they can't see
	cursed := hurt
	cursed.Effects = []Effect{secret, prone}
	lifted := event(2, CharacterUpdated, AudienceAll, nil, characterUpdatedPayload{CharacterID: ezmerelda, State: cursed, Previous: &hurt})
	if outs, _ := other.Apply(lifted); len(outs) != 0 {
		t.Errorf("another player learned the DM's curse was lifted: %s", sent(t, outs))
	}
	if got := sent(t, mustApply(t, dm, lifted)); strings.Contains(got, "Curse") {
		t.Errorf("the curse is gone for the DM too: %s", got)
	}
	// a concentration ended: read after its active spell went, the state before already has none
	dropped := event(3, CharacterUpdated, AudienceAll, nil, characterUpdatedPayload{CharacterID: ezmerelda, State: hurt,
		Previous: &hurt, Concentration: true})
	if outs, _ := owner.Apply(dropped); len(outs) != 1 {
		t.Errorf("her player isn't told her concentration ended: %d events", len(outs))
	}
}

func TestMarkersHealth(t *testing.T) {
	goblin := TokenRecord{ID: uuid.New(), SceneID: tavern, Kind: "marker", Name: ptr("Goblin"), Disposition: "hostile",
		Layer: "tokens", Play: &PlayState{Current: i32(3), Max: i32(7), ArmorClass: i32(15), Effects: []Effect{}}}
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	if v, _ := player.Token(goblin); v.Health == nil || v.Health.Current != nil || v.Health.ArmorClass != nil || v.Health.Cue != CueBloodied {
		t.Errorf("a player sees a goblin's cue, not its numbers or AC: %+v", v.Health)
	}
	player.Table.MarkerHealth = MarkerHealthHidden
	if v, _ := player.Token(goblin); v.Health.Cue != CueHidden {
		t.Errorf("with enemies' health hidden, its bar is locked: %+v", v.Health)
	}
	// a summon's player sees its numbers
	wolf := goblin
	wolf.ControllerCharacterID = ptr(ezmerelda)
	if v, _ := player.Token(wolf); v.Health.Current == nil || v.Health.ArmorClass == nil {
		t.Errorf("a summon's numbers go to its controller's player: %+v", v.Health)
	}
	// a hit that keeps the cue: players aren't sent the goblin's token.updated
	before := *goblin.Play
	after := before
	after.Current = i32(2)
	hitGoblin := goblin
	hitGoblin.Play = &after
	e := event(1, TokenUpdated, AudienceAll, ptr(tavern), tokenPayload{Token: hitGoblin, Previous: &before})
	player.Table.MarkerHealth = MarkerHealthCue
	if outs, _ := player.Apply(e); len(outs) != 0 {
		t.Errorf("a player was told of a hit that didn't change the goblin's cue: %s", sent(t, outs))
	}
	if outs, _ := viewerFor(ownerID, access.DM, ptr(tavern), nil).Apply(e); len(outs) != 1 {
		t.Error("the DM sees every hit")
	}
}

func mustApply(t *testing.T, v *Viewer, e Event) []Outgoing {
	t.Helper()
	outs, _ := v.Apply(e)
	if len(outs) != 1 {
		t.Fatalf("%s: want one message, got %d", v.UserID, len(outs))
	}
	return outs
}

// An effect joins the caster's concentration when it's the same spell: by catalog id when both have one, else by
// name whatever the case.
func TestJoinsConcentration(t *testing.T) {
	bless, blessAgain, hold := uuid.New(), uuid.New(), uuid.New()
	for _, c := range []struct {
		name      string
		spellID   *uuid.UUID
		spellName string
		effect    Effect
		joins     bool
	}{
		{"the same spell", &bless, "Bless", Effect{Name: "Bless", SpellID: &bless}, true},
		{"another spell", &bless, "Bless", Effect{Name: "Hold Person", SpellID: &hold}, false},
		{"the other edition's Bless", &bless, "Bless", Effect{Name: "Bless", SpellID: &blessAgain}, false},
		{"by name, any case", nil, "Bless", Effect{Name: "bless"}, true},
		{"a named effect on a cast spell", &bless, "Bless", Effect{Name: "BLESS"}, true},
		{"another name", nil, "Bless", Effect{Name: "Bane"}, false},
	} {
		if got := joinsConcentration(c.spellID, c.spellName, c.effect); got != c.joins {
			t.Errorf("%s: joins %v, want %v", c.name, got, c.joins)
		}
	}
}
