package playlog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/playlog"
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
	// server, or entered: rolled with real dice and told (Terms then unrolled, Total as told); an entry without it
	// is the server's
	Origin string `json:"origin,omitempty"`
	// an entered roll's d20 that counted, when the player said it came up 20 or 1
	Natural int `json:"natural,omitempty"`
	// an entered save told only as passed or failed (no total)
	Outcome string `json:"outcome,omitempty"`
	// an entered roll's: what its expression can come to; for damage that wasn't a critical hit, what one's could;
	// and the DM's note when the total only fits a critical hit
	Expected         *dice.Spread `json:"expected,omitempty"`
	ExpectedCritical *dice.Spread `json:"expected_critical,omitempty"`
	Note             string       `json:"note,omitempty"`
	// a save the game asked for (save.roll): a concentration save's DC, and what it did ("Two failures", "Kept")
	DC     int    `json:"dc,omitempty"`
	Result string `json:"result,omitempty"`
	// a save that failed without a roll, and why (Paralyzed): Outcome failed, nothing rolled
	AutoFail string `json:"auto_fail,omitempty"`
	// a sheet roll's offered dice it didn't use, which its card can add after the roll (Bardic Inspiration)
	Optional []sheetroll.Bonus `json:"optional,omitempty"`
	Added    []string          `json:"added,omitempty"`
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
	// what the player rolled with real dice, allowed when Dice (the campaign's play.dice) is players
	Entered *Entered
	Dice    string
}

// RollFromSheet rolls in.Request for its character and writes the entry in tx. From an attack's card it also gives
// the attack its damage entry, once: the second try is a 409. Send both after the commit (Publisher.Added, Updated).
func RollFromSheet(ctx context.Context, tx db.DBTX, build BuildFunc, die func(int) int, in SheetRoll) (
	RollResult, error) {
	if err := AllowEntered(in.Entered, in.Dice, true); err != nil {
		return RollResult{}, err
	}
	q := db.New(tx)
	request := in.Request
	characterID := in.CharacterID
	encounterID := in.EncounterID
	if in.ParentEntryID != nil {
		attack, payload, err := attackEntry(ctx, q, in)
		if err != nil {
			return RollResult{}, err
		}
		characterID = &payload.Sheet.CharacterID
		payload.damageOf(&request)
		if encounterID == nil {
			encounterID = attack.EncounterID
		}
	}
	if characterID == nil {
		return RollResult{}, httpx.Unprocessable("character_id: field required")
	}
	speaker, built, err := prepare(ctx, tx, build, in, *characterID, request)
	if err != nil {
		return RollResult{}, err
	}
	payload, err := sheetPayload(request, built, *characterID, in.ParentEntryID, in.Entered, die)
	if err != nil {
		return RollResult{}, err
	}
	if err := CheckRate(ctx, tx, in.CampaignID, in.UserID); err != nil {
		return RollResult{}, err
	}
	share, err := RollShare(ctx, tx, in.CampaignID, in.UserID)
	if err != nil {
		return RollResult{}, err
	}
	userID := in.UserID
	written, err := Write(ctx, tx, Draft{CampaignID: in.CampaignID, Kind: KindRolls, EncounterID: encounterID,
		Audience: ShareAudience(share), CharacterID: characterID, UserID: &userID, Speaker: speaker,
		Body: payload.Body(), Payload: payload, OpID: in.OpID})
	out := RollResult{Entry: written, CharacterID: *characterID, Spent: built.Spent}
	if err != nil || in.ParentEntryID == nil {
		return out, err
	}
	row, err := q.SetLogDamageEntry(ctx, db.SetLogDamageEntryParams{DamageEntryID: written.ID,
		UserID: in.UserID, ID: *in.ParentEntryID, CampaignID: in.CampaignID})
	if errors.Is(err, pgx.ErrNoRows) {
		return RollResult{}, httpx.Conflict("this attack's damage is rolled already")
	}
	if err != nil {
		return RollResult{}, err
	}
	updated := entryView(row)
	out.Updated = &updated
	return out, nil
}

// errNoBuilder: main didn't hand over the characters package's roll builder.
var errNoBuilder = errors.New("playlog: no sheet roll builder (SetSheetRolls wasn't called)")

// prepare is what a campaign roll and its preview share: the name it's written under (refused for a character the
// caller can't roll for), and the roll built with the caller's Next roll and role.
func prepare(ctx context.Context, tx db.DBTX, build BuildFunc, in SheetRoll, characterID uuid.UUID,
	request sheetroll.Request) (string, sheetroll.Built, error) {
	speaker, err := rollerFor(ctx, tx, in, characterID)
	if err != nil {
		return "", sheetroll.Built{}, err
	}
	if build == nil {
		return "", sheetroll.Built{}, errNoBuilder
	}
	request.Mode, request.DM = in.Mode, in.DM
	built, err := build(ctx, in.CampaignID, characterID, request)
	return speaker, built, err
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

// sheetPayload rolls the built roll (or takes what the player rolled with real dice) into its entry's payload.
func sheetPayload(request sheetroll.Request, built sheetroll.Built, characterID uuid.UUID, parentEntryID *uuid.UUID,
	entered *Entered, die func(int) int) (RollPayload, error) {
	if request.Kind == sheetroll.KindDeath {
		// it changes the character's death saves, so it's the table's (or the character's own) save.roll
		return RollPayload{}, httpx.Unprocessable("kind: a death save is the save.roll command")
	}
	payload, err := SheetPayload(request, built, characterID, parentEntryID, entered, die)
	// real dice take none afterwards yet
	if err == nil && payload.Origin == OriginServer && payload.AutoFail == "" {
		payload.Optional = built.Optional
	}
	return payload, err
}

// SheetPayload is a built sheet roll rolled with die (or as the player entered it) as its entry's payload: the
// table's save.roll writes its card with it.
func SheetPayload(request sheetroll.Request, built sheetroll.Built, characterID uuid.UUID, parentEntryID *uuid.UUID,
	entered *Entered, die func(int) int) (RollPayload, error) {
	// the builder's: Next roll, conditions and the sheet's sources together
	mode := built.Mode
	if mode == "" {
		mode = dice.Normal
	}
	payload := RollPayload{Source: RollSourceSheet, Kind: request.Kind, Purpose: built.Purpose, Mode: mode,
		Damage: built.Damage,
		Sheet: &SheetSource{CharacterID: characterID, Attack: request.Attack, Ability: request.Ability,
			Skill: request.Skill, Grip: request.Grip, DamageType: request.DamageType},
		ParentEntryID: parentEntryID, Critical: request.Critical, ModeReasons: built.ModeReasons,
		Skipped: built.Skipped}
	if built.AutoFail != "" {
		// nothing to roll or enter: it fails
		payload.Origin, payload.Outcome, payload.AutoFail, payload.Terms = OriginServer, OutcomeFailed, built.AutoFail,
			dice.Expression{}
		return payload, nil
	}
	if entered != nil {
		err := Enter(&payload, request.Kind, built.Expression, mode, request.Critical, *entered)
		return payload, err
	}
	rolled, total, err := dice.Roll(built.Expression, mode, die)
	if err != nil {
		return RollPayload{}, DiceError(err)
	}
	if request.Kind == sheetroll.KindDamage {
		total = max(total, 0)
	}
	payload.Origin, payload.Expression, payload.Terms, payload.Total = OriginServer, rolled.String(), rolled, total
	return payload, nil
}

// Body is the entry's text: the dice rolled, or what the player entered.
func (p RollPayload) Body() string {
	if p.AutoFail != "" {
		return p.Purpose + ": fails automatically (" + p.AutoFail + ")"
	}
	if p.Origin == OriginEntered {
		return EnteredBody(p.Purpose, p)
	}
	return RollBody(p.Purpose, p.Terms, p.Total)
}

// damageOf makes request the card's damage. A card from before keys has no key or variants: it goes by name, with
// what's Always on now.
func (p RollPayload) damageOf(request *sheetroll.Request) {
	request.Attack, request.AttackName, request.Critical = p.Damage.Attack, p.Damage.Attack, p.natural20()
	if p.Damage.Key != "" {
		request.Attack, request.Variants = p.Damage.Key, append([]uuid.UUID{}, p.Damage.Variants...)
	}
}

// natural20: the attack's d20 that counted came up 20, rolled or as entered.
func (p RollPayload) natural20() bool { return p.Natural == 20 || natural20(p.Terms) }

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
	// a save that would fail without a roll, and why (Paralyzed)
	AutoFail string `json:"auto_fail,omitempty"`
}

// PreviewSheetRoll builds in.Request as RollFromSheet would, for whoever may roll it, and rolls nothing.
func PreviewSheetRoll(ctx context.Context, tx db.DBTX, build BuildFunc, in SheetRoll) (RollPreview, error) {
	if in.CharacterID == nil {
		return RollPreview{}, httpx.Unprocessable("character_id: field required")
	}
	if in.ParentEntryID != nil {
		return RollPreview{}, httpx.Unprocessable("parent_entry_id: an attack card's damage is rolled, not previewed")
	}
	_, built, err := prepare(ctx, tx, build, in, *in.CharacterID, in.Request)
	if err != nil {
		return RollPreview{}, err
	}
	return previewOf(in.Request.Kind, built), nil
}

// previewOf is a built roll as its preview.
func previewOf(kind string, built sheetroll.Built) RollPreview {
	return RollPreview{Purpose: built.Purpose, Kind: kind, Terms: built.Expression, Mode: built.Mode,
		ModeReasons: built.ModeReasons, Skipped: built.Skipped, Optional: built.Optional, AutoFail: built.AutoFail}
}
