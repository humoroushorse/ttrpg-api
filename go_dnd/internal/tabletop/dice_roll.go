package tabletop

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/campaignlog"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
)

// The rolls the campaign log shows as cards (docs/vtt/lld-dnd.md, "Campaign log"): the dice panel's and /r's, and
// the game's own. Each carries its terms, labelled with where they came from, so every card draws the same way.

// Kinds of the game's own rolls (rollPayload.Roll).
const (
	RollInitiative  = "initiative"
	RollLastCharge  = "last_charge"
	RollRecharge    = "recharge"
	manualRollTitle = "Manual roll"
)

// rollPayload is a roll entry's payload.
type rollPayload struct {
	// "dice": the dice panel's or /r
	Source string `json:"source,omitempty"`
	// the game's: initiative, last_charge, recharge
	Roll string `json:"roll,omitempty"`
	// what it's for: "Stealth", "Fireball damage", "Initiative"
	Purpose    string          `json:"purpose"`
	Expression string          `json:"expression"`
	Mode       string          `json:"mode,omitempty"`
	Terms      dice.Expression `json:"terms"`
	Total      int             `json:"total"`
	Item       string          `json:"item,omitempty"`
	// a recharge: how many charges came back (at most what was used)
	Regained *int `json:"regained,omitempty"`
}

// rollBody is a roll as text, for screen readers and as the card's fallback: "Stealth: rolled 1d20 (14) + 3 DEX = 17".
func rollBody(purpose string, rolled dice.Expression, total int) string {
	return fmt.Sprintf("%s: rolled %s = %d", purpose, rolled.Breakdown(), total)
}

// diceError is a mistake in typed dice as the API answers it.
func diceError(err error) error {
	var mistake *dice.Error
	if errors.As(err, &mistake) {
		return httpx.Unprocessable("expression: %s", mistake.Message)
	}
	return err
}

// rollDice is dice.roll: the dice panel's roll or a /r line ("1d20 + @DEX adv # Stealth"). The server rolls; the
// entry has no scene, so it reaches its audience wherever they are, behind the curtain too. @STR to @CHA and @PB come
// from the character the roller speaks as (character_id, else their only one in the campaign).
func (c *command) rollDice() ([]Event, error) {
	var text string
	if present, err := c.f.decode("expression", &text, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("expression: field required"))
	}
	line, err := dice.ParseLine(text)
	if err != nil {
		return nil, diceError(err)
	}
	mode := dice.Normal
	if _, err := c.f.decode("mode", &mode, false); err != nil {
		return nil, err
	}
	switch {
	case mode == dice.Normal || mode == "":
		mode = line.Mode
	case line.Mode != dice.Normal && line.Mode != mode:
		return nil, httpx.Unprocessable("expression: its %s and mode %s cancel out: pick one", line.Mode, mode)
	}
	purpose := line.Purpose
	if _, err := c.f.decode("purpose", &purpose, false); err != nil {
		return nil, err
	}
	if purpose = strings.TrimSpace(purpose); len([]rune(purpose)) > dice.MaxPurpose {
		return nil, httpx.Unprocessable("purpose: at most %d characters", dice.MaxPurpose)
	}
	// left out: as the roller shares their rolls (campaign_member.roll_share)
	audience, err := c.f.shareField(ShareEveryone, ShareDMs, ShareSelf)
	if err == nil && !c.f.has("audience") {
		audience, err = c.rollAudience(false, c.userID)
	}
	if err != nil {
		return nil, err
	}
	expression := line.Expression
	speaker, characterID, err := c.rollSpeaker()
	if err != nil {
		return nil, err
	}
	if expression, err = c.resolveRefs(expression, characterID); err != nil {
		return nil, err
	}
	rolled, total, err := dice.Roll(expression, mode, rollDie)
	if err != nil {
		return nil, diceError(err)
	}
	if err := campaignlog.CheckRate(c.ctx, c.q.Conn(), c.scene.CampaignID, c.userID); err != nil {
		return nil, err
	}
	fightID, err := c.fightNow()
	if err != nil {
		return nil, err
	}
	title := purpose
	if title == "" {
		title = manualRollTitle
	}
	return nil, c.writeLog(campaignlog.Draft{Kind: campaignlog.KindRolls, EncounterID: fightID, Audience: audience,
		CharacterID: characterID, Speaker: speaker, Body: rollBody(title, rolled, total),
		Payload: rollPayload{Source: "dice", Purpose: purpose, Expression: rolled.String(), Mode: mode, Terms: rolled,
			Total: total}})
}

// rollSpeaker is who a roll is written as: character_id (one the caller plays), else as they write in the log.
func (c *command) rollSpeaker() (string, *uuid.UUID, error) {
	var characterID *uuid.UUID
	if _, err := c.f.decode("character_id", &characterID, true); err != nil {
		return "", nil, err
	}
	if characterID == nil {
		return campaignlog.SpeakerFor(c.ctx, c.q.Conn(), c.scene.CampaignID, c.userID, c.viewer.DM())
	}
	if !c.viewer.Editable[*characterID] {
		return "", nil, httpx.Unprocessable("character_id: not a character you play in this campaign")
	}
	name, _, err := campaignlog.Character(c.ctx, c.q.Conn(), *characterID)
	return name, characterID, err
}

// resolveRefs fills in @STR to @CHA and @PB from the character's sheet.
func (c *command) resolveRefs(e dice.Expression, characterID *uuid.UUID) (dice.Expression, error) {
	if len(e.Refs()) == 0 {
		return e, nil
	}
	if characterID == nil || c.stats == nil {
		return nil, httpx.Unprocessable("expression: @%s is a character's: speak as one of yours to use it", e.Refs()[0])
	}
	stats, err := c.stats(c.ctx, *characterID)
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
