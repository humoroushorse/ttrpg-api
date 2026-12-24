package campaignlog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"math/rand/v2"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/campaignlog"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

// The rolls the log shows as cards (docs/vtt/lld-dnd.md, "Campaign log"): the dice panel's and /r's, the game's own
// (initiative, recharges) and the sheet's (attacks, damage, saves, checks, skills). Each carries its terms, labelled
// with where they came from, so every card draws the same way.

// Where a roll came from (RollPayload.Source).
const (
	RollSourceDice  = "dice"
	RollSourceSheet = "sheet"
)

// RollPayload is a roll entry's payload.
type RollPayload struct {
	// the dice panel's or /r (dice), or a sheet's roll (sheet); empty for the game's own
	Source string `json:"source,omitempty"`
	// the game's: initiative, last_charge, recharge
	Roll string `json:"roll,omitempty"`
	// what it's for: "Stealth check", "Longsword attack", "Initiative"
	Purpose    string          `json:"purpose"`
	Expression string          `json:"expression"`
	Mode       string          `json:"mode,omitempty"`
	Terms      dice.Expression `json:"terms"`
	Total      int             `json:"total"`
	Item       string          `json:"item,omitempty"`
	// a recharge: how many charges came back (at most what was used)
	Regained *int `json:"regained,omitempty"`
	// a sheet roll's: attack, damage, save, check, skill
	Kind  string       `json:"kind,omitempty"`
	Sheet *SheetSource `json:"sheet,omitempty"`
	// an attack's: the damage its card offers, and the damage entry once rolled
	Damage        *sheetroll.DamageOffer `json:"damage,omitempty"`
	DamageEntryID *uuid.UUID             `json:"damage_entry_id,omitempty"`
	// a damage roll's: the attack it's for, and whether that was a natural 20
	ParentEntryID *uuid.UUID `json:"parent_entry_id,omitempty"`
	Critical      bool       `json:"critical,omitempty"`
	// why the d20 had advantage or disadvantage ("Disadvantage: Poisoned"), and what the roll left off ("Bless")
	ModeReasons []string `json:"mode_reasons,omitempty"`
	Skipped     []string `json:"skipped,omitempty"`
}

// SheetSource is what on the sheet a roll came from.
type SheetSource struct {
	CharacterID uuid.UUID `json:"character_id"`
	Attack      string    `json:"attack,omitempty"`
	Ability     string    `json:"ability,omitempty"`
	Skill       string    `json:"skill,omitempty"`
	Grip        string    `json:"grip,omitempty"`
	DamageType  string    `json:"damage_type,omitempty"`
}

// RollBody is a roll as text, for screen readers and as the card's fallback: "Stealth: rolled 1d20 (14) + 3 DEX = 17".
func RollBody(purpose string, rolled dice.Expression, total int) string {
	return fmt.Sprintf("%s: rolled %s = %d", purpose, rolled.Breakdown(), total)
}

// DiceError is a mistake in dice as the API answers it.
func DiceError(err error) error {
	var mistake *dice.Error
	if errors.As(err, &mistake) {
		return httpx.Unprocessable("expression: %s", mistake.Message)
	}
	return err
}

// rollDie rolls one die for a sheet roll from the REST route (the table's rolls use its own).
var rollDie = func(sides int) int { return rand.IntN(sides) + 1 }

// BuildFunc builds a character's roll from its sheet and what's on it in the campaign (its effects, conditions,
// exhaustion): the characters package's, which main hands over.
type BuildFunc func(ctx context.Context, campaignID, characterID uuid.UUID, r sheetroll.Request) (sheetroll.Built, error)

// RollResult is what RollFromSheet wrote: the roll's entry, the attack entry given its damage, and the effects the
// roll used up (a Bardic Inspiration die), for the caller to remove from the character as the table does.
type RollResult struct {
	Entry       Entry
	Updated     *Entry
	CharacterID uuid.UUID
	Spent       []uuid.UUID
}

// SheetRoll is a roll from a character's sheet, for the table or the sheet page to write.
type SheetRoll struct {
	CampaignID uuid.UUID
	UserID     uuid.UUID
	DM         bool
	// whose sheet; with a parent, the attack's (and this is ignored)
	CharacterID *uuid.UUID
	Request     sheetroll.Request
	Mode        string
	// a damage roll from an attack's card
	ParentEntryID *uuid.UUID
	EncounterID   *uuid.UUID
	// the request's Op-Id: a roll sent again is answered with the first one's entry (the REST route checks)
	OpID *uuid.UUID
}

// RollFromSheet rolls in.Request for its character and writes the entry in tx. From an attack's card it also gives
// the attack its damage entry, once: the second try is a 409. Send both after the commit (Publisher.Added, Updated).
func RollFromSheet(ctx context.Context, tx db.DBTX, build BuildFunc, die func(int) int, in SheetRoll) (
	RollResult, error) {
	written, updated, characterID, spent, err := rollFromSheet(ctx, tx, build, die, in)
	return RollResult{Entry: written, Updated: updated, CharacterID: characterID, Spent: spent}, err
}

func rollFromSheet(ctx context.Context, tx db.DBTX, build BuildFunc, die func(int) int, in SheetRoll) (
	Entry, *Entry, uuid.UUID, []uuid.UUID, error) {
	none := uuid.Nil
	q := db.New(tx)
	request := in.Request
	characterID := in.CharacterID
	encounterID := in.EncounterID
	if in.ParentEntryID != nil {
		attack, payload, err := attackEntry(ctx, q, in)
		if err != nil {
			return Entry{}, nil, none, nil, err
		}
		characterID, request.Attack = &payload.Sheet.CharacterID, payload.Damage.Attack
		request.Critical = natural20(payload.Terms)
		if encounterID == nil {
			encounterID = attack.EncounterID
		}
	}
	if characterID == nil {
		return Entry{}, nil, none, nil, httpx.Unprocessable("character_id: field required")
	}
	speaker, err := rollerFor(ctx, tx, in, *characterID)
	if err != nil {
		return Entry{}, nil, none, nil, err
	}
	if build == nil {
		return Entry{}, nil, none, nil, errors.New("campaignlog: no sheet roll builder (SetSheetRolls wasn't called)")
	}
	request.Mode, request.DM = in.Mode, in.DM
	built, err := build(ctx, in.CampaignID, *characterID, request)
	if err != nil {
		return Entry{}, nil, none, nil, err
	}
	// the builder's: Next roll, conditions and the sheet's sources together
	mode := built.Mode
	rolled, total, err := dice.Roll(built.Expression, mode, die)
	if err != nil {
		return Entry{}, nil, none, nil, DiceError(err)
	}
	if request.Kind == sheetroll.KindDamage {
		total = max(total, 0)
	}
	if err := CheckRate(ctx, tx, in.CampaignID, in.UserID); err != nil {
		return Entry{}, nil, none, nil, err
	}
	share, err := RollShare(ctx, tx, in.CampaignID, in.UserID)
	if err != nil {
		return Entry{}, nil, none, nil, err
	}
	if mode == "" {
		mode = dice.Normal
	}
	payload := RollPayload{Source: RollSourceSheet, Kind: request.Kind, Purpose: built.Purpose,
		Expression: rolled.String(), Mode: mode, Terms: rolled, Total: total, Damage: built.Damage,
		Sheet: &SheetSource{CharacterID: *characterID, Attack: request.Attack, Ability: request.Ability,
			Skill: request.Skill, Grip: request.Grip, DamageType: request.DamageType},
		ParentEntryID: in.ParentEntryID, Critical: request.Critical, ModeReasons: built.ModeReasons,
		Skipped: built.Skipped}
	userID := in.UserID
	written, err := Write(ctx, tx, Draft{CampaignID: in.CampaignID, Kind: KindRolls, EncounterID: encounterID,
		Audience: ShareAudience(share), CharacterID: characterID, UserID: &userID, Speaker: speaker,
		Body: RollBody(built.Purpose, rolled, total), Payload: payload, OpID: in.OpID})
	if err != nil || in.ParentEntryID == nil {
		return written, nil, *characterID, built.Spent, err
	}
	row, err := q.SetLogDamageEntry(ctx, db.SetLogDamageEntryParams{DamageEntryID: written.ID,
		UserID: in.UserID, ID: *in.ParentEntryID, CampaignID: in.CampaignID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, nil, none, nil, httpx.Conflict("this attack's damage is rolled already")
	}
	if err != nil {
		return Entry{}, nil, none, nil, err
	}
	updated := entryView(row)
	return written, &updated, *characterID, built.Spent, nil
}

// attackEntry is the to-hit entry a damage roll comes from: one the caller sees, rolled by them unless they're a
// DM, offering damage it doesn't have yet.
func attackEntry(ctx context.Context, q *db.Queries, in SheetRoll) (Entry, RollPayload, error) {
	if in.Request.Kind != sheetroll.KindDamage {
		return Entry{}, RollPayload{}, httpx.Unprocessable("kind: an attack's card rolls damage")
	}
	row, err := q.LogEntry(ctx, db.LogEntryParams{ID: *in.ParentEntryID, CampaignID: in.CampaignID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, RollPayload{}, httpx.NotFound("Log entry %s not found", *in.ParentEntryID)
	}
	if err != nil {
		return Entry{}, RollPayload{}, err
	}
	e := entryView(row)
	if !e.visible(in.UserID, in.DM) {
		return Entry{}, RollPayload{}, httpx.NotFound("Log entry %s not found", *in.ParentEntryID)
	}
	var payload RollPayload
	if err := json.Unmarshal(e.Payload, &payload); err != nil || e.Kind != KindRolls ||
		payload.Kind != sheetroll.KindAttack || payload.Damage == nil || payload.Sheet == nil {
		return Entry{}, RollPayload{}, httpx.Unprocessable("parent_entry_id: not an attack roll that offers damage")
	}
	if payload.DamageEntryID != nil {
		return Entry{}, RollPayload{}, httpx.Conflict("this attack's damage is rolled already")
	}
	if !in.DM && (e.UserID == nil || *e.UserID != in.UserID) {
		return Entry{}, RollPayload{}, httpx.Forbidden("only whoever rolled the attack, or a DM, rolls its damage")
	}
	return e, payload, nil
}

// rollerFor is the name the roll is written under: the character's, when the caller owns it in the campaign, or
// any of the campaign's characters for a DM.
func rollerFor(ctx context.Context, tx db.DBTX, in SheetRoll, characterID uuid.UUID) (string, error) {
	if !in.DM {
		return SpeakerAs(ctx, tx, in.CampaignID, in.UserID, characterID)
	}
	name, err := db.New(tx).CampaignCharacterName(ctx, db.CampaignCharacterNameParams{CampaignID: in.CampaignID,
		ID: characterID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", httpx.Unprocessable("character_id: not a character in this campaign")
	}
	return name, err
}

// natural20: the attack's d20 that counted came up 20.
func natural20(terms dice.Expression) bool {
	for _, t := range terms {
		if t.Sides != 20 || len(t.Rolls) == 0 {
			continue
		}
		kept := 0
		if t.Kept != nil {
			kept = *t.Kept
		}
		return t.Rolls[kept] == 20
	}
	return false
}

// RollPreview is a sheet roll as it would be built, nothing rolled or written: for a table without the app's dice,
// where the player only wants to know what to add.
type RollPreview struct {
	Purpose     string          `json:"purpose"`
	Kind        string          `json:"kind"`
	Terms       dice.Expression `json:"terms"`
	Mode        string          `json:"mode"`
	ModeReasons []string        `json:"mode_reasons,omitempty"`
	Skipped     []string        `json:"skipped,omitempty"`
	// offered bonuses that would apply if used (a Bardic Inspiration die), each used up when it is
	Optional []sheetroll.Bonus `json:"optional,omitempty"`
}

// PreviewSheetRoll builds in.Request as RollFromSheet would, for whoever may roll it, and rolls nothing.
func PreviewSheetRoll(ctx context.Context, tx db.DBTX, build BuildFunc, in SheetRoll) (RollPreview, error) {
	if in.CharacterID == nil {
		return RollPreview{}, httpx.Unprocessable("character_id: field required")
	}
	if in.ParentEntryID != nil {
		return RollPreview{}, httpx.Unprocessable("parent_entry_id: an attack card's damage is rolled, not previewed")
	}
	if _, err := rollerFor(ctx, tx, in, *in.CharacterID); err != nil {
		return RollPreview{}, err
	}
	if build == nil {
		return RollPreview{}, errors.New("campaignlog: no sheet roll builder (SetSheetRolls wasn't called)")
	}
	request := in.Request
	request.Mode, request.DM = in.Mode, in.DM
	built, err := build(ctx, in.CampaignID, *in.CharacterID, request)
	if err != nil {
		return RollPreview{}, err
	}
	return RollPreview{Purpose: built.Purpose, Kind: request.Kind, Terms: built.Expression, Mode: built.Mode,
		ModeReasons: built.ModeReasons, Skipped: built.Skipped, Optional: built.Optional}, nil
}
