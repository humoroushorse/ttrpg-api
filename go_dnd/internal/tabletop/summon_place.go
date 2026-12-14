package tabletop

import (
	"slices"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// SummonPlace puts one catalog creature down as a summon: from a spell's summon option, or any creature (no spell).
const SummonPlace = "summon.place"

var summonCommandFields = map[string][]string{
	SummonPlace: {"monster_id", "controller_character_id", "x", "y", "spell_id", "option", "name"},
}

// placeSummon is summon.place: one creature with its stat block, its hit points (average) and AC. With a spell, it
// must be one of that summon option's, and the spell's control decides the token: obeys you, the controller's party
// summon; friendly, a friendly marker the DM moves; uncontrolled, a hostile one. DMs place any; players for a
// character they play while the table lets them place summons, up to its cap. Range and room aren't checked here.
func (c *command) placeSummon() ([]Event, error) {
	var monsterID uuid.UUID
	if present, err := c.f.decode("monster_id", &monsterID, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("monster_id: field required"))
	}
	var controller *uuid.UUID
	if _, err := c.f.decode("controller_character_id", &controller, true); err != nil {
		return nil, err
	}
	if !c.who.Can(access.PlaceTokens) {
		if err := c.who.RequireSummon(controller, c.viewer.Editable, c.table.placement()); err != nil {
			return nil, err
		}
	}
	if controller != nil && !c.viewer.Known[*controller] {
		return nil, httpx.Unprocessable("controller_character_id: not a character in this campaign")
	}
	name, _, err := c.f.text("name", 200, true, false)
	if err != nil {
		return nil, err
	}
	control, err := c.summonControl(monsterID)
	if err != nil {
		return nil, err
	}
	m, err := c.monster(monsterID, !c.allowNonSRD)
	if err != nil {
		return nil, err
	}
	if name == nil {
		name = &m.Name
	}
	size := monsterSize(m.Size)
	var x, y float64
	if err := c.position(size, true, &x, &y); err != nil {
		return nil, err
	}
	params := db.AddTokenParams{CampaignID: c.scene.CampaignID, SceneID: c.scene.ID, Kind: "marker", Name: name,
		Disposition: "party", ControllerCharacterID: controller, ImageUrl: m.TokenUrl, X: x, Y: y, SizeCells: size,
		Layer: access.LayerTokens, MonsterID: &m.ID, HpCurrent: m.HitPoints, HpMax: m.HitPoints,
		ArmorClass: m.ArmorClass, By: c.userID}
	switch control {
	case "friendly":
		params.Disposition, params.ControllerCharacterID = "friendly", nil
	case "uncontrolled":
		params.Disposition, params.ControllerCharacterID = "hostile", nil
		if err := c.numbered(&params); err != nil {
			return nil, err
		}
	}
	if !c.who.Can(access.PlaceTokens) && params.ControllerCharacterID != nil {
		if err := c.summonCap(*params.ControllerCharacterID); err != nil {
			return nil, err
		}
	}
	row, err := c.q.AddToken(c.ctx, params)
	if err != nil {
		return nil, err
	}
	rec, err := c.record(row.ID)
	if err != nil {
		return nil, err
	}
	if view, ok := c.viewer.Token(rec); ok {
		c.answer = &view
	}
	// the answer's seq is the token's: a hidden trap's notice (the DMs') goes first
	entered, err := c.trapsEntered(row.ID, nil, x, y, size)
	if err != nil {
		return nil, err
	}
	e, err := c.event(draft{typ: TokenAdded, audience: tokenAudience(accessToken(rec)), payload: tokenPayload{Token: rec}})
	return append(entered, e), err
}

// summonControl: with a spell, the monster must be one of the option named, and the spell's control comes back;
// without one, the creature obeys whoever controls it.
func (c *command) summonControl(monsterID uuid.UUID) (string, error) {
	var spellID *uuid.UUID
	if _, err := c.f.decode("spell_id", &spellID, true); err != nil {
		return "", err
	}
	if spellID == nil {
		if c.f.has("option") {
			return "", httpx.Unprocessable("option: only with spell_id")
		}
		return "obeys_you", nil
	}
	option := 0
	if _, err := c.f.decode("option", &option, false); err != nil {
		return "", err
	}
	summons, err := spellSummonsOf(c.ctx, c.q, *spellID)
	if err != nil {
		return "", httpx.Unprocessable("spell_id: %v", err)
	}
	if option < 0 || option >= len(summons.Options) {
		return "", httpx.Unprocessable("option: %s has %d summon options", summons.Name, len(summons.Options))
	}
	chosen := summons.Options[option]
	if !slices.ContainsFunc(chosen.Creatures, func(s SummonCreature) bool { return s.ID == monsterID }) {
		return "", httpx.Unprocessable("monster_id: not one of %s's (%s)", summons.Name, chosen.Label)
	}
	return chosen.Control, nil
}

// numbered gives a hostile marker the scene's next number, and players only that, as the scene says.
func (c *command) numbered(params *db.AddTokenParams) error {
	number, err := c.q.NextTokenNumber(c.ctx, db.NextTokenNumberParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID})
	if err != nil {
		return err
	}
	params.Number = &number
	if parseSettings(c.scene.Settings).TokenReveal == "numbers" {
		empty := "" // players see only the number
		params.PlayerName = &empty
	}
	return nil
}

// summonCap: a player's character has at most the table's summons on a scene.
func (c *command) summonCap(character uuid.UUID) error {
	n, err := c.q.CountSummons(c.ctx, db.CountSummonsParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID,
		CharacterID: character})
	if err != nil {
		return err
	}
	if int(n) >= c.table.SummonsPerCharacter {
		return httpx.Conflict("that character already has %d summons on this scene, the table's most", n)
	}
	return nil
}
