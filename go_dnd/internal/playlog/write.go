package playlog

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/middleware"
	db "github.com/humoroushorse/go_dnd/internal/repository/playlog"
)

// Each person may write this many messages and dice panel rolls per rateWindow in a campaign (RecentWrites): a stuck
// key or a script mustn't flood everyone's log.
const (
	writesPerWindow = 10
	rateWindow      = "10 seconds"
)

// Draft is an entry to write. Audience defaults to everyone; a whisper's (AudienceUsers) needs Recipients.
type Draft struct {
	CampaignID  uuid.UUID
	Kind        string
	EncounterID *uuid.UUID
	Audience    string
	Recipients  []uuid.UUID
	CharacterID *uuid.UUID
	// who wrote it or made it happen; nil for none
	UserID  *uuid.UUID
	Speaker string
	Body    string
	// what the kind shows besides the text; marshalled as a JSON object
	Payload any
	OpID    *uuid.UUID
}

// Write adds the entry inside the caller's transaction. Send it once the transaction commits (Publisher.Added).
func Write(ctx context.Context, tx db.DBTX, d Draft) (Entry, error) {
	audience := d.Audience
	if audience == "" {
		audience = campaignfeed.AudienceAll
	}
	recipients := d.Recipients
	if recipients == nil {
		recipients = []uuid.UUID{}
	}
	payload := []byte("{}")
	if d.Payload != nil {
		raw, err := json.Marshal(d.Payload)
		if err != nil {
			return Entry{}, err
		}
		payload = raw
	}
	speaker := d.Speaker
	if speaker == "" {
		speaker = "Someone"
	}
	row, err := db.New(tx).AddLogEntry(ctx, db.AddLogEntryParams{CampaignID: d.CampaignID, Kind: d.Kind,
		EncounterID: d.EncounterID, Audience: audience, Recipients: recipients, CharacterID: d.CharacterID,
		Speaker: truncate(speaker, 200), Body: truncate(d.Body, maxBody), Payload: payload, OpID: d.OpID,
		UserID: d.UserID})
	if err != nil {
		return Entry{}, err
	}
	return entryView(row), nil
}

// truncate keeps the first n characters (not bytes) of text.
func truncate(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n])
}

// SpeakerFor is who someone writes as in the campaign's log: a player with exactly one live character in it speaks as
// that character; a DM, or a player with none or several, under their own name.
func SpeakerFor(ctx context.Context, tx db.DBTX, campaignID, userID uuid.UUID, dm bool) (string, *uuid.UUID, error) {
	row, err := db.New(tx).Speaker(ctx, db.SpeakerParams{CampaignID: campaignID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "Someone", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	if !dm && row.Characters == 1 {
		if id, err := uuid.Parse(row.CharacterID); err == nil && row.CharacterName != "" {
			return row.CharacterName, &id, nil
		}
	}
	if row.Username == "" {
		return "Someone", nil, nil
	}
	return row.Username, nil, nil
}

// SpeakerAs is the name of the character a member speaks as: a live one of theirs in the campaign, else a 422.
func SpeakerAs(ctx context.Context, tx db.DBTX, campaignID, userID, characterID uuid.UUID) (string, error) {
	name, err := db.New(tx).OwnedCampaignCharacter(ctx, db.OwnedCampaignCharacterParams{CampaignID: campaignID,
		ID: characterID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", httpx.Unprocessable("character_id: not one of your characters in this campaign")
	}
	return name, err
}

// CheckRate is a 429 when the person wrote writesPerWindow messages and rolls (the dice panel's, the sheet's) in the
// campaign in the last rateWindow. Their payloads have source "dice" or "sheet".
func CheckRate(ctx context.Context, tx db.DBTX, campaignID, userID uuid.UUID) error {
	writes, err := db.New(tx).RecentWrites(ctx, db.RecentWritesParams{CampaignID: campaignID, UserID: userID})
	if err != nil {
		return err
	}
	if writes >= writesPerWindow {
		return httpx.TooManyRequests("that's %d messages and rolls in %s: wait a moment", writes, rateWindow)
	}
	return nil
}

// Publisher sends log events on the campaign feed, after the write's commit.
type Publisher struct {
	feed *campaignfeed.Feed
}

func NewPublisher(feed *campaignfeed.Feed) *Publisher { return &Publisher{feed: feed} }

func (p *Publisher) send(ctx context.Context, typ string, e Entry, entry bool) {
	// a character's own log has no campaign feed: its sheet reads what it wrote
	if p == nil || e.CampaignID == nil {
		return
	}
	event := campaignfeed.Event{Type: typ, CampaignID: *e.CampaignID, At: time.Now().UTC(),
		TraceID: middleware.GetTraceIDFromContext(ctx), For: e.audience()}
	if e.UserID != nil {
		event.By = *e.UserID
	}
	if entry {
		raw, err := json.Marshal(e)
		if err != nil {
			return
		}
		event.Entry = raw
	} else {
		event.EntryID = &e.ID
	}
	p.feed.Publish(ctx, event)
}

// Added sends entries just written.
func (p *Publisher) Added(ctx context.Context, entries ...Entry) {
	for _, e := range entries {
		p.send(ctx, campaignfeed.LogAdded, e, true)
	}
}

// Updated sends an entry after an edit.
func (p *Publisher) Updated(ctx context.Context, e Entry) {
	p.send(ctx, campaignfeed.LogUpdated, e, true)
}

// Removed sends that an entry is gone: its id, to whoever could see it.
func (p *Publisher) Removed(ctx context.Context, e Entry) {
	p.send(ctx, campaignfeed.LogRemoved, e, false)
}

// Cleared tells every member the log lost entries: read it again.
func (p *Publisher) Cleared(ctx context.Context, campaignID, by uuid.UUID) {
	if p == nil {
		return
	}
	p.feed.Publish(ctx, campaignfeed.Event{Type: campaignfeed.LogCleared, CampaignID: campaignID, By: by,
		At: time.Now().UTC(), TraceID: middleware.GetTraceIDFromContext(ctx)})
}
