package tabletop

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// The dice panel (docs/vtt/lld-dnd.md, "Dice"): rolls outside the game's own (initiative, recharges), for testing
// or boredom, kept as the table's last diceRollsKept, each to its audience.
const (
	DiceRoll   = "dice.roll"
	DiceRolled = "dice.rolled"
	// the campaign's play settings changed (campaign.settings.play): everyone, so prompts follow
	PlayUpdated = "play.updated"
)

const diceRollsKept = 50

var diceCommandFields = map[string][]string{
	DiceRoll: {"expression", "mode", "audience"},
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

// DiceRollView is a roll as the API returns it (VttDiceRoll).
type DiceRollView struct {
	ID         uuid.UUID       `json:"id"`
	UserID     uuid.UUID       `json:"user_id"`
	Name       string          `json:"name"`
	Expression string          `json:"expression"`
	Mode       string          `json:"mode"`
	Terms      json.RawMessage `json:"terms"`
	Total      int32           `json:"total"`
	Audience   string          `json:"audience"`
	CreatedAt  string          `json:"created_at"`
}

func diceRollView(id, userID uuid.UUID, username *string, expression, mode string, terms []byte, total int32,
	audience string, createdAt pgtype.Timestamptz) DiceRollView {
	name := "Someone"
	if username != nil && *username != "" {
		name = *username
	}
	return DiceRollView{ID: id, UserID: userID, Name: name, Expression: expression, Mode: mode, Terms: terms,
		Total: total, Audience: audienceShare(audience), CreatedAt: httpx.Timestamp(createdAt.Time)}
}

// rollDice: the server rolls; the event has no scene, so it reaches its audience wherever they are, behind the
// curtain too.
func (c *command) rollDice() ([]Event, error) {
	var text string
	if present, err := c.f.decode("expression", &text, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("expression: field required"))
	}
	mode := dice.Normal
	if _, err := c.f.decode("mode", &mode, false); err != nil {
		return nil, err
	}
	audience, err := c.f.shareField(ShareEveryone, ShareDMs, ShareSelf)
	if err != nil {
		return nil, err
	}
	expression, err := dice.Parse(text)
	var rolled dice.Expression
	var total int
	if err == nil {
		rolled, total, err = dice.Roll(expression, mode, rollDie)
	}
	var mistake *dice.Error
	if errors.As(err, &mistake) {
		return nil, httpx.Unprocessable("expression: %s", mistake.Message)
	}
	if err != nil {
		return nil, err
	}
	terms, err := json.Marshal(rolled)
	if err != nil {
		return nil, err
	}
	row, err := c.q.AddDiceRoll(c.ctx, db.AddDiceRollParams{CampaignID: c.scene.CampaignID, UserID: c.userID,
		Expression: rolled.String(), Mode: mode, Terms: terms, Total: int32(total), Audience: audience})
	if err != nil {
		return nil, err
	}
	if err := c.q.TrimDiceRolls(c.ctx, db.TrimDiceRollsParams{CampaignID: c.scene.CampaignID, Kept: diceRollsKept}); err != nil {
		return nil, err
	}
	view := diceRollView(row.ID, row.UserID, row.Username, row.Expression, row.Mode, row.Terms, row.Total, row.Audience,
		row.CreatedAt)
	e, err := appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID,
		draft{typ: DiceRolled, audience: audience, payload: view})
	return []Event{e}, err
}

// diceRolls are the table's last rolls the viewer may see, newest first, for the state.
func diceRolls(ctx context.Context, q *db.Queries, viewer *Viewer, campaignID uuid.UUID) ([]DiceRollView, error) {
	rows, err := q.DiceRolls(ctx, db.DiceRollsParams{CampaignID: campaignID, ViewerID: viewer.UserID, Dm: viewer.DM(),
		Kept: diceRollsKept})
	if err != nil {
		return nil, err
	}
	out := make([]DiceRollView, len(rows))
	for i, row := range rows {
		out[i] = diceRollView(row.ID, row.UserID, row.Username, row.Expression, row.Mode, row.Terms, row.Total,
			row.Audience, row.CreatedAt)
	}
	return out, nil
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
