package tabletop

import (
	"errors"
	"math"
	"math/rand/v2"
	"regexp"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/humoroushorse/go_dnd/internal/rules"
)

// Monsters from the catalog on the map (docs/vtt/lld-dnd.md, "Monster instances").

// MonsterPlace puts count of a catalog monster on the scene (DMs).
const MonsterPlace = "monster.place"

var monsterCommandFields = map[string][]string{
	MonsterPlace: {"monster_id", "count", "x", "y", "layer", "hit_points", "srd_only"},
}

const maxMonstersPlaced = 20

var creatureSizeCells = map[string]float64{"Tiny": 0.5, "Small": 1, "Medium": 1, "Large": 2, "Huge": 3, "Gargantuan": 4}

var hitDicePattern = regexp.MustCompile(`^\s*(\d+)d(\d+)\s*(?:([+-])\s*(\d+))?\s*$`)

// swapped in tests
var rollDie = func(sides int) int { return rand.IntN(sides) + 1 }

func (c *command) placeMonsters() ([]Event, error) {
	if err := c.who.Require(access.PlaceTokens); err != nil {
		return nil, err
	}
	var monsterID uuid.UUID
	if present, err := c.f.decode("monster_id", &monsterID, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("monster_id: field required"))
	}
	count := 1
	if _, err := c.f.decode("count", &count, false); err != nil {
		return nil, err
	}
	if count < 1 || count > maxMonstersPlaced {
		return nil, httpx.Unprocessable("count must be 1 to %d", maxMonstersPlaced)
	}
	layer := access.LayerTokens
	if _, err := c.f.decode("layer", &layer, false); err != nil {
		return nil, err
	}
	if err := oneOf("layer", layer, access.LayerTokens, access.LayerDM); err != nil {
		return nil, err
	}
	hitPoints := "average"
	if _, err := c.f.decode("hit_points", &hitPoints, false); err != nil {
		return nil, err
	}
	if err := oneOf("hit_points", hitPoints, "average", "rolled"); err != nil {
		return nil, err
	}
	srdOnly := true
	if _, err := c.f.decode("srd_only", &srdOnly, false); err != nil {
		return nil, err
	}
	if !srdOnly && !c.allowNonSRD {
		return nil, httpx.Forbidden("srd_only: this server places only SRD monsters (TABLE_ALLOW_NON_SRD is off)")
	}
	m, err := c.monster(monsterID, srdOnly)
	if err != nil {
		return nil, err
	}
	if hitPoints == "rolled" && (m.HitDice == nil || !hitDicePattern.MatchString(*m.HitDice)) {
		return nil, httpx.Unprocessable("hit_points: %s has no hit dice to roll", m.Name)
	}
	size := monsterSize(m.Size)
	var x, y float64
	if err := c.position(size, true, &x, &y); err != nil {
		return nil, err
	}
	spots, err := c.monsterSpots(x, y, size, count)
	if err != nil {
		return nil, err
	}
	var playerName *string
	if parseSettings(c.scene.Settings).TokenReveal == "numbers" {
		empty := "" // players see only the number
		playerName = &empty
	}
	events := make([]Event, 0, count)
	for _, spot := range spots {
		number, err := c.q.NextTokenNumber(c.ctx, db.NextTokenNumberParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID})
		if err != nil {
			return nil, err
		}
		hp := m.HitPoints
		if hitPoints == "rolled" {
			rolled := rollHitPoints(*m.HitDice)
			hp = &rolled
		}
		row, err := c.q.AddToken(c.ctx, db.AddTokenParams{CampaignID: c.scene.CampaignID, SceneID: c.scene.ID,
			Kind: "marker", Name: &m.Name, PlayerName: playerName, Number: &number, Disposition: "hostile",
			ImageUrl: m.TokenUrl, X: spot[0], Y: spot[1], SizeCells: size, Layer: layer, MonsterID: &m.ID,
			HpCurrent: hp, HpMax: hp, ArmorClass: m.ArmorClass, By: c.userID})
		if err != nil {
			return nil, err
		}
		rec, err := c.record(row.ID)
		if err != nil {
			return nil, err
		}
		if view, ok := c.viewer.Token(rec); ok {
			c.placed = append(c.placed, view)
		}
		e, err := c.event(draft{typ: TokenAdded, audience: tokenAudience(accessToken(rec)), payload: tokenPayload{Token: rec}})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// monster: an edition the campaign's rules allow; only SRD monsters unless srdOnly is off (development).
func (c *command) monster(id uuid.UUID, srdOnly bool) (db.MonsterToPlaceRow, error) {
	raw, err := c.q.CampaignRules(c.ctx, c.scene.CampaignID)
	if err != nil {
		return db.MonsterToPlaceRow{}, err
	}
	ruleSet, err := rules.Parse(raw, rules.Default())
	if err != nil {
		ruleSet = rules.Default()
	}
	m, err := c.q.MonsterToPlace(c.ctx, db.MonsterToPlaceParams{ID: id, BaseEdition: int32(ruleSet.Edition)})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && m.Deleted) {
		return db.MonsterToPlaceRow{}, httpx.Unprocessable("monster_id: monster %s not found", id)
	}
	if err != nil {
		return db.MonsterToPlaceRow{}, err
	}
	if !m.IsSrd && srdOnly {
		return db.MonsterToPlaceRow{}, httpx.Unprocessable("monster_id: only monsters in the System Reference Document go on the map")
	}
	ok, why := ruleSet.Allows(rules.Entry{Category: "monster", Year: int(m.DndVersionYear), UnearthedArcana: m.IsUnearthedArcana,
		SourceSlug: m.SourceSlug, BaseEditionHasIt: m.BaseHasVersion})
	if !ok {
		return db.MonsterToPlaceRow{}, httpx.Unprocessable("monster_id: the campaign's rules don't allow %s: %s", m.Name, why)
	}
	return m, nil
}

// monsterSpots: the first goes where the DM dropped them, the rest in the free cells nearest it.
func (c *command) monsterSpots(x, y, size float64, count int) ([][2]float64, error) {
	spots := [][2]float64{{x, y}}
	if count == 1 {
		return spots, nil
	}
	rows, err := c.q.SceneTokens(c.ctx, c.scene.ID)
	if err != nil {
		return nil, err
	}
	cells := newOccupancy(int(c.scene.WidthCells), int(c.scene.HeightCells))
	for _, t := range rows {
		cells.add(t.X, t.Y, t.SizeCells)
	}
	cells.add(x, y, size)
	whole := int(math.Ceil(size))
	for len(spots) < count {
		sx, sy, ok := cells.nearest(x+size/2, y+size/2, whole)
		if !ok {
			return nil, httpx.Conflict("there's room for %d of them on the scene", len(spots))
		}
		spots = append(spots, [2]float64{float64(sx), float64(sy)})
		cells.add(float64(sx), float64(sy), float64(whole))
	}
	return spots, nil
}

// monsterSize: the largest it may be ("Small or Medium" is one cell either way).
func monsterSize(sizes []string) float64 {
	cells := 0.0
	for _, s := range sizes {
		cells = max(cells, creatureSizeCells[s])
	}
	if cells == 0 {
		return 1
	}
	return cells
}

// rollHitPoints rolls "18d10 + 36"; the caller checked it matches hitDicePattern.
func rollHitPoints(dice string) int32 {
	parts := hitDicePattern.FindStringSubmatch(dice)
	n, _ := strconv.Atoi(parts[1])
	sides, _ := strconv.Atoi(parts[2])
	total := 0
	for range min(n, 200) {
		total += rollDie(max(sides, 1))
	}
	if parts[4] != "" {
		bonus, _ := strconv.Atoi(parts[4])
		if parts[3] == "-" {
			bonus = -bonus
		}
		total += bonus
	}
	return int32(min(max(total, 1), 100_000))
}

// monsterBonuses is the catalog's initiative bonus of each monster among tokens, for its combatant.
func (c *command) monsterBonuses(tokens ...TokenRecord) (map[uuid.UUID]int32, error) {
	var ids []uuid.UUID
	for _, t := range tokens {
		if t.MonsterID != nil {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := c.q.MonsterInitiativeBonuses(c.ctx, db.MonsterInitiativeBonusesParams{TokenIds: ids, CampaignID: c.scene.CampaignID})
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]int32, len(rows))
	for _, r := range rows {
		out[r.TokenID] = min(max(r.InitiativeBonus, -50), 50)
	}
	return out, nil
}
