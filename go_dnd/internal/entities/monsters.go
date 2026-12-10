package entities

import (
	"fmt"

	"github.com/humoroushorse/go_dnd/internal/grid"
	"github.com/humoroushorse/go_dnd/internal/table"
)

// statBlockKeys are the ETL's flat fields that go into stat_block; py_dnd's monsters/schemas.py keeps
// the same list (STAT_BLOCK_KEYS).
var statBlockKeys = []string{
	"swarm_size", "speed_walk", "speed_fly", "speed_swim", "speed_climb", "speed_burrow", "can_hover",
	"speed_notes", "ability_scores", "saving_throws", "skills", "senses", "languages", "challenge_rating_lair",
	"challenge_rating_coven", "proficiency_bonus_text", "xp_lair", "initiative_proficiency", "gear", "traits",
	"actions", "bonus_actions", "reactions", "legendary_actions", "legendary_action_intro",
	"legendary_action_uses", "legendary_action_uses_lair", "spellcasting", "damage_vulnerabilities",
	"damage_resistances", "damage_immunities", "condition_immunities", "environments", "summoned_by_spell",
	"source_page",
}

// gatherStatBlock: a row that brings its own stat_block keeps it.
func gatherStatBlock(doc map[string]any) {
	if _, ok := doc["stat_block"]; ok {
		return
	}
	block := map[string]any{}
	for _, key := range statBlockKeys {
		if v, ok := doc[key]; ok {
			block[key] = v
		}
	}
	doc["stat_block"] = block
}

// creatureType: a summoned spirit's may be compound ("Celestial, Fey or Fiend"), and filtering on
// Celestial finds it too.
var creatureType = func() table.Col {
	c := required("creature_type", grid.Set)
	c.SetCondition = func(arg func(any) string, values []string) string {
		return fmt.Sprintf(`regexp_split_to_array(t.creature_type, ',\s*|\s+or\s+') && %s::text[]`, arg(values))
	}
	return c
}()

// challengeRating sorts as a number: 1/8, 1/4 and 1/2 as fractions; anything else (none) last.
var challengeRating = func() table.Col {
	c := optionalText("challenge_rating", grid.Set)
	c.SortSQL = `CASE WHEN t.challenge_rating ~ '^[0-9]+$' THEN t.challenge_rating::numeric
WHEN t.challenge_rating ~ '^[0-9]+/[0-9]+$' THEN split_part(t.challenge_rating, '/', 1)::numeric
	/ NULLIF(split_part(t.challenge_rating, '/', 2)::numeric, 0) END`
	return c
}()

// sizes in order, for sorting; py_dnd's features/monsters/router.py keeps the same list (MONSTER_SIZES)
const sizeOrder = `ARRAY['Tiny', 'Small', 'Medium', 'Large', 'Huge', 'Gargantuan']::text[]`

// size: "Small or Medium" lists both. Filtering on Small finds it, and it sorts by its smallest
var size = func() table.Col {
	c := textList("size")
	c.Grid = grid.Set
	c.SetCondition = func(arg func(any) string, values []string) string {
		return fmt.Sprintf("t.size && %s::text[]", arg(values))
	}
	c.SortSQL = "(SELECT min(array_position(" + sizeOrder + ", size_name)) FROM unnest(t.size) AS size_name)"
	return c
}()

func optionalInt(name string, kind grid.Kind) table.Col {
	return table.Col{Name: name, Type: table.Int, Nullable: true, Grid: kind}
}

// Monsters is dnd.monster: stat blocks. The table places the SRD ones (is_srd) as tokens.
var Monsters = func() Entity {
	e := newEntity("dnd.monster", "monster", "monsters", "Monster", "Monster", "Monsters",
		size,
		creatureType,
		textList("creature_subtypes"),
		optionalText("alignment", 0),
		optionalInt("armor_class", grid.Number), // null when it's a formula
		optionalText("armor_class_text", 0),
		optionalInt("hit_points", grid.Number),
		optionalText("hit_points_text", 0),
		optionalText("hit_dice", 0),
		challengeRating,
		optionalInt("xp", grid.Number),
		optionalInt("proficiency_bonus", 0),
		optionalInt("initiative_bonus", 0),
		optionalInt("initiative_score", 0),
		optionalInt("passive_perception", 0),
		optionalText("token_url", 0),
		table.Col{Name: "is_summon", Type: table.Bool, Grid: grid.Boolean},
		table.Col{Name: "is_srd", Type: table.Bool, Grid: grid.Boolean},
		table.Col{Name: "stat_block", Type: table.JSON, Shape: "object"},
	)
	e.PrepareRow = gatherStatBlock
	return e
}()
