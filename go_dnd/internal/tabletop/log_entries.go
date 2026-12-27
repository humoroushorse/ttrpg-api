package tabletop

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// The campaign log's entries for what happens at the table (docs/vtt/lld-dnd.md, "Campaign log"): rolls, spells and
// actions, items, rests and the clock, and a fight's summary when it ends. A command writes them in its transaction;
// write sends them once it commits. Rolls, spells and actions in a fight belong to it, and go when it ends.

// logTx is a table write's transaction that gathers the log entries the write made, for write to send after the
// commit. Commands reach it through their queries (Queries.Conn).
type logTx struct {
	pgx.Tx
	entries []playlog.Entry
	// entries the write changed (an attack roll given its damage roll)
	updated []playlog.Entry
	// a fight's entries went: every open log reads again
	cleared bool
}

func (c *command) logBook() *logTx {
	lt, _ := c.q.Conn().(*logTx)
	return lt
}

// writeLog writes an entry for the command's campaign, by its caller unless d says whose it is. Outside a table write
// (a scene copy) it's written and not sent.
func (c *command) writeLog(d playlog.Draft) error {
	_, err := c.writeLogEntry(d)
	return err
}

func (c *command) writeLogEntry(d playlog.Draft) (playlog.Entry, error) {
	if c.q == nil { // a rule worked out with no database (tests)
		return playlog.Entry{}, nil
	}
	d.CampaignID = c.scene.CampaignID
	if d.UserID == nil {
		userID := c.userID
		d.UserID = &userID
	}
	if d.OpID == nil {
		d.OpID = c.logOpID
	}
	e, err := playlog.Write(c.ctx, c.q.Conn(), d)
	if err != nil {
		return e, err
	}
	if lt := c.logBook(); lt != nil {
		lt.entries = append(lt.entries, e)
	}
	return e, nil
}

// fightNow is the fight running on the command's scene, for the entries that belong to it; nil outside one.
func (c *command) fightNow() (*uuid.UUID, error) {
	if c.scene.ID == uuid.Nil {
		return nil, nil
	}
	rows, err := c.q.SceneEncounters(c.ctx, db.SceneEncountersParams{CampaignID: c.scene.CampaignID,
		SceneIds: []uuid.UUID{c.scene.ID}})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	id := rows[0].ID
	return &id, nil
}

// rollAudience is who a roll goes to: a marker's to the DMs, anyone else's as whose roll it is shares their rolls.
func (c *command) rollAudience(marker bool, whose uuid.UUID) (string, error) {
	if marker {
		return campaignfeed.AudienceDMs, nil
	}
	share, err := playlog.RollShare(c.ctx, c.q.Conn(), c.scene.CampaignID, whose)
	return playlog.ShareAudience(share), err
}

// speaker is who the caller writes as in the log (playlog.SpeakerFor).
func (c *command) speaker() (string, error) {
	name, _, err := playlog.SpeakerFor(c.ctx, c.q.Conn(), c.scene.CampaignID, c.userID, c.viewer.DM())
	return name, err
}

// logInitiative: a combatant's initiative roll, in its fight. A marker's goes to the DMs, under its true name.
// logInitiative writes the roll's card: the d20, then bonus (the sheet's terms, rolled), and why the d20 had
// advantage or disadvantage. One rolled at the table is enterInitiative's.
func (c *command) logInitiative(f *fight, cb *db.DndVttCombatant, tok TokenRecord, mode string,
	bonus dice.Expression, reasons []string) error {
	if c.q == nil {
		return nil
	}
	audience, err := c.rollAudience(tok.CharacterID == nil, c.userID)
	if err != nil {
		return err
	}
	terms := append(dice.Expression{d20Term(int(*cb.Roll), mode, f.dice[cb.TokenID])}, bonus...)
	total := int(*cb.Initiative)
	id := f.encounter.ID
	return c.writeLog(playlog.Draft{Kind: playlog.KindRolls, EncounterID: &id, Audience: audience,
		CharacterID: tok.CharacterID, Speaker: logName(tok, true), Body: playlog.RollBody("Initiative", terms, total),
		Payload: playlog.RollPayload{Roll: RollInitiative, Purpose: "Initiative", Expression: terms.String(), Mode: mode,
			Terms: terms, Total: total, ModeReasons: reasons, Origin: playlog.OriginServer}})
}

// origin is a game roll's: entered when the command carried the dice rolled at the table in field, else the server's.
func (c *command) origin(field string) string {
	if c.f.has(field) {
		return playlog.OriginEntered
	}
	return playlog.OriginServer
}

// d20Term is a d20 already rolled: kept, and with advantage or disadvantage both, the other dropped.
func d20Term(kept int, mode string, both [2]int32) dice.Term {
	t := dice.Term{Sign: 1, Count: 1, Sides: 20, Rolls: []int{kept}}
	if mode != RollAdvantage && mode != RollDisadvantage {
		return t
	}
	t.Rolls, t.Label, t.Keep, t.KeepCount = []int{int(both[0]), int(both[1])}, mode, dice.KeepHighest, 1
	if mode == RollDisadvantage {
		t.Keep = dice.KeepLowest
	}
	at := 0
	if int(both[0]) != kept {
		at = 1
	}
	t.Kept, t.Dropped = &at, []int{1 - at}
	return t
}

// numberTerm is a bonus with where it came from; a negative one is subtracted.
func numberTerm(n int, label string) dice.Term {
	sign := 1
	if n < 0 {
		sign, n = -1, -n
	}
	return dice.Term{Sign: sign, Value: &n, Label: label}
}

// logCast: a character cast a spell (from an item: that's its own entry too).
func (c *command) logCast(casterID uuid.UUID, spellName string, level int, slot string) error {
	name, _, err := playlog.Character(c.ctx, c.q.Conn(), casterID)
	if err != nil {
		return err
	}
	fightID, err := c.fightNow()
	if err != nil {
		return err
	}
	body := "cast " + spellName
	if level > 0 {
		body += fmt.Sprintf(" (level %d)", level)
	}
	payload := map[string]any{"spell": spellName, "level": level, "slot": slot}
	if c.itemResult != nil {
		body += " from " + c.itemResult.Name
		payload["item"] = c.itemResult.Name
	}
	if err := c.writeLog(playlog.Draft{Kind: playlog.KindSpells, EncounterID: fightID, CharacterID: &casterID,
		Speaker: name, Body: body, Payload: payload}); err != nil {
		return err
	}
	if c.itemResult != nil {
		return c.logItemUse(casterID, c.itemResult)
	}
	return nil
}

// logCalledOff: a cast waiting to be placed was taken back, its slot with it.
func (c *command) logCalledOff(casterID uuid.UUID, spellName string) error {
	name, _, err := playlog.Character(c.ctx, c.q.Conn(), casterID)
	if err != nil {
		return err
	}
	fightID, err := c.fightNow()
	if err != nil {
		return err
	}
	return c.writeLog(playlog.Draft{Kind: playlog.KindSpells, EncounterID: fightID, CharacterID: &casterID,
		Speaker: name, Body: "called off casting " + spellName, Payload: map[string]any{"called_off": spellName}})
}

// logAction: an action taken, from the turn's lists (an item's is its own entry). A marker's goes to the DMs.
func (c *command) logAction(t target, code, uses, key string) error {
	if code == ActionItem {
		return nil
	}
	name, audience := "", campaignfeed.AudienceAll
	if t.characterID != nil {
		var err error
		if name, _, err = playlog.Character(c.ctx, c.q.Conn(), *t.characterID); err != nil {
			return err
		}
	} else {
		record, err := c.record(t.marker.ID)
		if err != nil {
			return err
		}
		name, audience = logName(record, true), campaignfeed.AudienceDMs
	}
	fightID, err := c.fightNow()
	if err != nil {
		return err
	}
	how := map[string]string{UsesBonusAction: " (bonus action)", UsesReaction: " (reaction)"}[uses]
	body := "took the " + actionName(code) + " action" + how
	if code == ActionFeature {
		body = "used " + keyName(key) + how
	}
	return c.writeLog(playlog.Draft{Kind: playlog.KindSpells, EncounterID: fightID, Audience: audience,
		CharacterID: t.characterID, Speaker: name, Body: body,
		Payload: map[string]any{"action": code, "uses": uses, "entry_key": key}})
}

// logItemUse: an item used or its charges spent, and the last charge's d20 as a roll of its own.
func (c *command) logItemUse(characterID uuid.UUID, result *ItemUseResult) error {
	name, _, err := playlog.Character(c.ctx, c.q.Conn(), characterID)
	if err != nil {
		return err
	}
	body := fmt.Sprintf("used %s (%d left)", result.Name, result.Quantity)
	if result.ChargesLeft != nil && result.ChargesMax != nil {
		body = fmt.Sprintf("spent %s of %s (%d of %d left)", howMany(result.spent, "charge"), result.Name,
			*result.ChargesLeft, *result.ChargesMax)
	}
	if err := c.writeLog(playlog.Draft{Kind: playlog.KindItems, CharacterID: &characterID, Speaker: name,
		Body: body, Payload: map[string]any{"item": result.Name, "character_item_id": result.CharacterItemID}}); err != nil {
		return err
	}
	if result.LastChargeRoll == nil {
		return nil
	}
	audience, err := c.rollAudience(false, c.userID)
	if err != nil {
		return err
	}
	fightID, err := c.fightNow()
	if err != nil {
		return err
	}
	roll := *result.LastChargeRoll
	terms := dice.Expression{d20Term(roll, RollNormal, [2]int32{})}
	purpose := result.Name + ": last charge"
	body = playlog.RollBody(purpose, terms, roll)
	if roll == 1 && result.LastCharge != "" {
		body += ". " + result.LastCharge
	}
	return c.writeLog(playlog.Draft{Kind: playlog.KindRolls, EncounterID: fightID, Audience: audience,
		CharacterID: &characterID, Speaker: name, Body: body,
		Payload: playlog.RollPayload{Roll: RollLastCharge, Purpose: purpose, Expression: terms.String(), Terms: terms,
			Total: roll, Item: result.Name, Origin: c.origin("last_charge_roll")}})
}

// logItemUndo: a use of a character's items taken back.
func (c *command) logItemUndo(characterID uuid.UUID) error {
	name, _, err := playlog.Character(c.ctx, c.q.Conn(), characterID)
	if err != nil {
		return err
	}
	return c.writeLog(playlog.Draft{Kind: playlog.KindItems, CharacterID: &characterID, Speaker: name,
		Body: "took back the last use of their items", Payload: map[string]any{"undo": true}})
}

// logRecharges: what came back to a character's items. A roll goes as its holder shares their rolls, as theirs; all
// charges back, or a roll still waiting, to everyone.
func (c *command) logRecharges(characterID uuid.UUID, items []rechargedItem) error {
	name, owner, err := playlog.Character(c.ctx, c.q.Conn(), characterID)
	if err != nil {
		return err
	}
	for _, it := range items {
		d := playlog.Draft{Kind: playlog.KindItems, CharacterID: &characterID, Speaker: name,
			Payload: map[string]any{"item": it.Name, "recharge": it.Dice, "regained": it.Regained, "rolls": it.Rolls}}
		switch {
		case it.Pending:
			d.Body = it.Name + "'s recharge waits for its roll"
		case it.All || it.Regained == nil:
			d.Body = fmt.Sprintf("%s regained all its charges (%d of %d)", it.Name, it.ChargesLeft, it.ChargesMax)
		default:
			if owner != nil {
				d.UserID = owner
				if d.Audience, err = c.rollAudience(false, *owner); err != nil {
					return err
				}
			}
			d.Kind = playlog.KindRolls
			terms := it.terms
			for i := range terms {
				if terms[i].IsDice() && terms[i].Label == "" {
					terms[i].Label = it.Name
				}
			}
			total := 0
			for _, t := range terms {
				for _, n := range t.Rolls {
					total += t.Sign * n
				}
				if t.Value != nil {
					total += t.Sign * *t.Value
				}
			}
			purpose := it.Name + " recharge"
			payload := playlog.RollPayload{Roll: RollRecharge, Purpose: purpose, Expression: terms.String(),
				Terms: terms, Total: total, Item: it.Name, Regained: it.Regained, Origin: playlog.OriginServer}
			rolled := playlog.RollBody(purpose, terms, total)
			if it.told != nil {
				payload.Total, payload.Origin = *it.told, playlog.OriginEntered
				rolled = playlog.EnteredBody(purpose, payload)
			}
			d.Body = fmt.Sprintf("%s. %s back: %d of %d", rolled, howMany(*it.Regained, "charge"), it.ChargesLeft,
				it.ChargesMax)
			d.Payload = payload
		}
		if err := c.writeLog(d); err != nil {
			return err
		}
	}
	return nil
}

// logRest: characters rested, as one entry.
func (c *command) logRest(characterIDs []uuid.UUID, kind string) error {
	names := make([]string, 0, len(characterIDs))
	for _, id := range characterIDs {
		name, _, err := playlog.Character(c.ctx, c.q.Conn(), id)
		if err != nil {
			return err
		}
		names = append(names, name)
	}
	speaker, err := c.speaker()
	if err != nil {
		return err
	}
	return c.writeLog(playlog.Draft{Kind: playlog.KindRestTime, Speaker: speaker,
		Body:    fmt.Sprintf("%s took a %s rest", andList(names), kind),
		Payload: map[string]any{"rest": kind, "character_ids": characterIDs}})
}

// logClock: the campaign's clock moved.
func (c *command) logClock(to ClockView) error {
	speaker, err := c.speaker()
	if err != nil {
		return err
	}
	when := fmt.Sprintf("day %d, %s", to.Day, to.Part)
	if to.Exact {
		when = fmt.Sprintf("day %d, %02d:%02d (%s)", to.Day, to.Minute/60, to.Minute%60, to.Part)
	}
	return c.writeLog(playlog.Draft{Kind: playlog.KindRestTime, Speaker: speaker,
		Body: "moved the clock to " + when, Payload: map[string]any{"clock": to}})
}

// actionName is a standard action's name in either edition.
func actionName(code string) string {
	for _, list := range standardActions {
		for _, a := range list {
			if a.code == code {
				return a.name
			}
		}
	}
	return keyName(code)
}

// keyName reads a list entry's key as a name: feature:cunning-action is Cunning Action.
func keyName(key string) string {
	slug := key[strings.LastIndex(key, ":")+1:]
	words := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' || r == '_' })
	for i, w := range words {
		runes := []rune(w)
		runes[0] = unicode.ToUpper(runes[0])
		words[i] = string(runes)
	}
	if len(words) == 0 {
		return "a feature"
	}
	return strings.Join(words, " ")
}

// logName is a token's name in the log: its true name for the DMs, else what players see.
func logName(t TokenRecord, dm bool) string {
	name := ""
	switch {
	case !dm && t.PlayerName != nil:
		return *t.PlayerName
	case t.Name != nil:
		name = *t.Name
	case t.CharacterName != nil:
		name = *t.CharacterName
	}
	if t.Number != nil {
		name = fmt.Sprintf("%s %d", name, *t.Number)
	}
	if strings.TrimSpace(name) == "" {
		return "Someone"
	}
	return name
}

func howMany(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// andList: "Bryn", "Bryn and Cass", "Bryn, Cass and Ash".
func andList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
