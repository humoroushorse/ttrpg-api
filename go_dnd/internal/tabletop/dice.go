package tabletop

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// The dice panel (docs/vtt/lld-dnd.md, "Dice"): rolls outside the game's own (initiative, recharges), for testing
// or boredom. Each is a Rolls entry in the campaign log (payload source "dice"), to its audience, sent as the log's
// entries are.
const (
	DiceRoll = "dice.roll"
	// a roll from a character's sheet: an attack, its damage, a save, a check, a skill (playlog.RollFromSheet)
	SheetRoll = "roll.sheet"
	// the campaign's play settings changed (campaign.settings.play): everyone, so prompts follow
	PlayUpdated = "play.updated"
)

var diceCommandFields = map[string][]string{
	DiceRoll: {"expression", "mode", "audience", "purpose", "character_id"},
	SheetRoll: {"kind", "character_id", "attack", "ability", "skill", "grip", "damage_type", "mode", "parent_entry_id",
		"use", "skip", "entered"},
}

// Who a roll or a measure is for, as the API names it, and as events and rows store it.
const (
	ShareEveryone = "everyone"
	ShareDMs      = "dms"
	ShareSelf     = "self"
)

var shareAudience = map[string]string{ShareEveryone: AudienceAll, ShareDMs: AudienceSelfDMs, ShareSelf: AudienceSelf}

func audienceShare(audience string) string {
	for share, stored := range shareAudience {
		if stored == audience {
			return share
		}
	}
	return ShareEveryone
}

// shareField is the command's audience as stored (default everyone), one of allowed.
func (f fields) shareField(allowed ...string) (string, error) {
	share := ShareEveryone
	if _, err := f.decode("audience", &share, false); err != nil {
		return "", err
	}
	if err := oneOf("audience", share, allowed...); err != nil {
		return "", err
	}
	return shareAudience[share], nil
}

// sees is whether the event's audience includes the viewer, before the per-type rules.
func (v *Viewer) sees(e Event) bool {
	actor := e.ActorID != nil && *e.ActorID == v.UserID
	switch e.Audience {
	case AudienceDMs:
		return v.DM()
	case AudienceSelf:
		return actor
	case AudienceSelfDMs:
		return actor || v.DM()
	}
	return true
}

// Lock takes the table's lock in a campaign write's transaction, before the write touches any campaign row.
func (t *Table) Lock(ctx context.Context, tx pgx.Tx, campaignID, by uuid.UUID) error {
	_, err := lock(ctx, db.New(tx), campaignID, by)
	return err
}

// PlayUpdated logs that the campaign's play settings changed, in the campaign write's transaction, after Lock.
func (t *Table) PlayUpdated(ctx context.Context, tx pgx.Tx, campaignID, by uuid.UUID, play access.Play) ([]Event, error) {
	e, err := appendEvent(ctx, db.New(tx), campaignID, by, nil, draft{typ: PlayUpdated, audience: AudienceAll,
		payload: map[string]access.Play{"play": play}})
	return []Event{e}, err
}
