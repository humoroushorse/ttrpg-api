package tabletop

import "testing"

func TestPlural(t *testing.T) {
	for name, want := range map[string]string{
		"Ghoul":             "Ghouls",
		"Giant Wolf Spider": "Giant Wolf Spiders",
		"Dretch":            "Dretches",
		"Manes":             "Manes",
		"fey":               "fey",
		"undead":            "undead",
		"monstrosity":       "monstrosities",
		"Werewolf":          "Werewolves",
		"Pony":              "Ponies",
		"Donkey":            "Donkeys",
		"human":             "humans",
	} {
		if got := plural(name); got != want {
			t.Errorf("plural(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestSummonLabel(t *testing.T) {
	creatures := func(names ...string) []SummonCreature {
		out := make([]SummonCreature, len(names))
		for i, name := range names {
			out[i] = SummonCreature{Name: name}
		}
		return out
	}
	half := 0.5
	cases := []struct {
		option summonOption
		view   SummonOptionView
		crMax  *float64
		want   string
	}{
		{summonOption{From: "stat_blocks"}, SummonOptionView{Count: 1, Creatures: creatures("Bestial Spirit")}, nil,
			"Bestial Spirit"},
		{summonOption{From: "stat_blocks"}, SummonOptionView{Count: 1, Creatures: creatures("Skeleton", "Zombie")}, nil,
			"Skeleton or Zombie"},
		{summonOption{From: "stat_blocks"}, SummonOptionView{Count: 3, UpTo: true, Creatures: creatures("Ghoul")}, nil,
			"up to 3 Ghouls"},
		{summonOption{From: "stat_blocks"}, SummonOptionView{Count: 8, UpTo: true, Creatures: creatures("Dretch", "Manes")},
			nil, "up to 8 Dretches or Manes"},
		{summonOption{From: "stat_blocks"},
			SummonOptionView{Count: 1, Creatures: creatures("Camel", "Elk", "Mastiff", "Pony", "Warhorse")}, nil,
			"1 of 5 kinds"},
		{summonOption{From: "query", Query: &summonQuery{CreatureTypes: []string{"Fey"}}}, SummonOptionView{Count: 4},
			&half, "4 fey of CR 1/2 or lower"},
		{summonOption{From: "query", Query: &summonQuery{CreatureTypes: []string{"Beast"}}}, SummonOptionView{Count: 1},
			&half, "1 beast of CR 1/2 or lower"},
		{summonOption{From: "query", Query: &summonQuery{CreatureTypes: []string{"Fiend"},
			CreatureSubtypes: []string{"Demon"}}}, SummonOptionView{Count: 2}, &half, "2 demons of CR 1/2 or lower"},
	}
	for _, c := range cases {
		if got := summonLabel(c.option, c.view, c.crMax); got != c.want {
			t.Errorf("summonLabel = %q, want %q", got, c.want)
		}
	}
}
