package tabletop

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// The table's rolls in the campaign log: the dice panel's and /r's, the game's own (initiative, recharges), and the
// sheet's (roll.sheet, through playlog.RollFromSheet).
// Kinds of the game's own rolls (rollPayload.Roll).
const (
	RollInitiative  = "initiative"
	RollLastCharge  = "last_charge"
	RollRecharge    = "recharge"
	manualRollTitle = "Manual roll"
)

// a roll entry's payload and text are playlog.RollPayload and RollBody; diceError is its DiceError
var diceError = playlog.DiceError

// rollDice is dice.roll: the dice panel's roll or a /r line ("1d20 + @DEX adv # Stealth"). The server rolls; the
// entry has no scene, so it reaches its audience wherever they are, behind the curtain too. @STR to @CHA and @PB come
// from the character the roller speaks as (character_id, else their only one in the campaign).
func (c *command) rollDice() ([]Event, error) {
	asked, err := c.f.diceRoll()
	if err != nil {
		return nil, err
	}
	// left out: as the roller shares their rolls (campaign_member.roll_share)
	audience, err := c.f.shareField(ShareEveryone, ShareDMs, ShareSelf)
	if err == nil && !c.f.has("audience") {
		audience, err = c.rollAudience(false, c.userID)
	}
	if err != nil {
		return nil, err
	}
	speaker, characterID, err := c.rollSpeaker()
	if err != nil {
		return nil, err
	}
	expression, err := resolveRefs(c.ctx, c.stats, asked.expression, characterID)
	if err != nil {
		return nil, err
	}
	rolled, total, err := dice.Roll(expression, asked.mode, rollDie)
	if err != nil {
		return nil, diceError(err)
	}
	if err := playlog.CheckRate(c.ctx, c.q.Conn(), c.scene.CampaignID, c.userID); err != nil {
		return nil, err
	}
	fightID, err := c.fightNow()
	if err != nil {
		return nil, err
	}
	return nil, c.writeLog(playlog.Draft{Kind: playlog.KindRolls, EncounterID: fightID, Audience: audience,
		CharacterID: characterID, Speaker: speaker, Body: playlog.RollBody(asked.title(), rolled, total),
		Payload: asked.payload(rolled, total)})
}

// diceAsk is a dice.roll's expression (its @ references not filled in yet), mode and purpose.
type diceAsk struct {
	expression    dice.Expression
	mode, purpose string
}

// diceRoll reads dice.roll's expression, mode and purpose; the expression's own "adv" and "# Stealth" count when
// the fields leave them out.
func (f fields) diceRoll() (diceAsk, error) {
	var text string
	if present, err := f.decode("expression", &text, false); err != nil || !present {
		return diceAsk{}, firstErr(err, httpx.Unprocessable("expression: field required"))
	}
	line, err := dice.ParseLine(text)
	if err != nil {
		return diceAsk{}, diceError(err)
	}
	mode := dice.Normal
	if _, err := f.decode("mode", &mode, false); err != nil {
		return diceAsk{}, err
	}
	switch {
	case mode == dice.Normal || mode == "":
		mode = line.Mode
	case line.Mode != dice.Normal && line.Mode != mode:
		return diceAsk{}, httpx.Unprocessable("expression: its %s and mode %s cancel out: pick one", line.Mode, mode)
	}
	purpose := line.Purpose
	if _, err := f.decode("purpose", &purpose, false); err != nil {
		return diceAsk{}, err
	}
	if purpose = strings.TrimSpace(purpose); len([]rune(purpose)) > dice.MaxPurpose {
		return diceAsk{}, httpx.Unprocessable("purpose: at most %d characters", dice.MaxPurpose)
	}
	return diceAsk{expression: line.Expression, mode: mode, purpose: purpose}, nil
}

// title is what the entry's text calls the roll.
func (a diceAsk) title() string {
	if a.purpose == "" {
		return manualRollTitle
	}
	return a.purpose
}

func (a diceAsk) payload(rolled dice.Expression, total int) playlog.RollPayload {
	return playlog.RollPayload{Source: playlog.RollSourceDice, Purpose: a.purpose, Expression: rolled.String(),
		Mode: a.mode, Terms: rolled, Total: total, Origin: playlog.OriginServer}
}

// rollSpeaker is who a roll is written as: character_id (one the caller plays), else as they write in the log.
func (c *command) rollSpeaker() (string, *uuid.UUID, error) {
	var characterID *uuid.UUID
	if _, err := c.f.decode("character_id", &characterID, true); err != nil {
		return "", nil, err
	}
	if characterID == nil {
		return playlog.SpeakerFor(c.ctx, c.q.Conn(), c.scene.CampaignID, c.userID, c.viewer.DM())
	}
	if !c.viewer.Editable[*characterID] {
		return "", nil, httpx.Unprocessable("character_id: not a character you play in this campaign")
	}
	name, _, err := playlog.Character(c.ctx, c.q.Conn(), *characterID)
	return name, characterID, err
}

// resolveRefs fills in @STR to @CHA and @PB from the character's sheet.
func resolveRefs(ctx context.Context, sheetStats StatsFunc, e dice.Expression, characterID *uuid.UUID) (
	dice.Expression, error) {
	if len(e.Refs()) == 0 {
		return e, nil
	}
	if characterID == nil || sheetStats == nil {
		return nil, httpx.Unprocessable("expression: @%s is a character's: speak as one of yours to use it", e.Refs()[0])
	}
	stats, err := sheetStats(ctx, *characterID)
	if err != nil {
		return nil, err
	}
	resolved, err := e.Resolve(func(ref string) (int, bool) {
		if ref == "PB" {
			return stats.ProficiencyBonus, true
		}
		n, ok := stats.Modifiers[strings.ToLower(ref)]
		return n, ok
	})
	return resolved, diceError(err)
}

// rollSheet is roll.sheet: a roll from a character's sheet, built on the server so the bonuses are the sheet's and
// what's on the character (its effects, conditions, exhaustion). From an attack's card (parent_entry_id) it's that
// attack's damage, critical after a natural 20. With entered, what the player rolled with real dice (the campaign's
// play.dice players). Like dice.roll, the entry reaches its audience wherever they are, and belongs to the fight on
// the command's scene. An effect the roll used up (a Bardic Inspiration die) goes.
func (c *command) rollSheet() ([]Event, error) {
	var in playlog.SheetRoll
	for field, value := range map[string]*string{"kind": &in.Request.Kind, "attack": &in.Request.Attack,
		"ability": &in.Request.Ability, "skill": &in.Request.Skill, "grip": &in.Request.Grip,
		"damage_type": &in.Request.DamageType} {
		if _, err := c.f.decode(field, value, false); err != nil {
			return nil, err
		}
	}
	for field, value := range map[string]*[]string{"use": &in.Request.Use, "skip": &in.Request.Skip} {
		if _, err := c.f.decode(field, value, false); err != nil {
			return nil, err
		}
	}
	in.Mode = dice.Normal
	if _, err := c.f.decode("mode", &in.Mode, false); err != nil {
		return nil, err
	}
	if err := oneOf("mode", in.Mode, dice.Normal, dice.Advantage, dice.Disadvantage); err != nil {
		return nil, err
	}
	if _, err := c.f.decode("character_id", &in.CharacterID, true); err != nil {
		return nil, err
	}
	if _, err := c.f.decode("parent_entry_id", &in.ParentEntryID, true); err != nil {
		return nil, err
	}
	if _, err := c.f.decode("entered", &in.Entered, true); err != nil {
		return nil, err
	}
	fightID, err := c.fightNow()
	if err != nil {
		return nil, err
	}
	in.CampaignID, in.UserID, in.DM, in.EncounterID = c.scene.CampaignID, c.userID, c.viewer.DM(), fightID
	in.Dice = c.who.Play.Dice
	result, err := playlog.RollFromSheet(c.ctx, c.q.Conn(), c.rolls, rollDie, in)
	if err != nil {
		return nil, err
	}
	if lt := c.logBook(); lt != nil {
		lt.entries = append(lt.entries, result.Entry)
		if result.Updated != nil {
			lt.updated = append(lt.updated, *result.Updated)
		}
	}
	return spendEffects(c.ctx, c.q, c.who, c.st, c.scene, result.CharacterID, result.Spent, c.userID, c.stats)
}

// spendEffects removes effects a sheet roll used up from the character, as effect.remove does.
func spendEffects(ctx context.Context, q *db.Queries, who access.Campaign, st db.LockTableStateRow,
	scene db.DndVttScene, characterID uuid.UUID, ids []uuid.UUID, by uuid.UUID, stats StatsFunc) ([]Event, error) {
	var events []Event
	for _, id := range ids {
		f := fields{}
		for key, value := range map[string]uuid.UUID{"character_id": characterID, "effect_id": id} {
			raw, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			f[key] = raw
		}
		c, err := newCommand(ctx, q, who, st, scene, by, nil, f, stats)
		if err != nil {
			return nil, err
		}
		e, err := c.removeEffect()
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// SpendEffects is spendEffects for a sheet roll made outside the table (the sheet page's), in the roll's
// transaction; the returned function sends the events once it commits (playlog.EffectSpender).
func (t *Table) SpendEffects(ctx context.Context, tx pgx.Tx, who access.Campaign, characterID uuid.UUID,
	ids []uuid.UUID, by uuid.UUID) (func(context.Context), error) {
	q := db.New(tx)
	st, err := lock(ctx, q, who.ID, by)
	if err != nil {
		return nil, err
	}
	scene := db.DndVttScene{CampaignID: who.ID}
	if at := current(st); at != nil {
		if scene, err = liveScene(ctx, q, who.ID, *at); err != nil {
			return nil, err
		}
	}
	events, err := spendEffects(ctx, q, who, st, scene, characterID, ids, by, t.stats)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) { t.Publish(ctx, events) }, nil
}
