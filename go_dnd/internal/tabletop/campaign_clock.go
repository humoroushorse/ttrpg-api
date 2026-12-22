package tabletop

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/clock"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// The campaign's clock (docs/vtt/lld-dnd.md, "Clock"): campaign state in dnd.campaign_clock, set from the table by
// its DMs. A change is a table event with no scene, so every table follows it, behind the curtain too; it says the
// dawns, dusks and midnights it went past, which recharge items.
const (
	ClockSet     = "clock.set"
	ClockNext    = "clock.next"
	ClockChanged = "clock.changed"
)

var clockCommandFields = map[string][]string{
	ClockSet:  {"day", "minute", "exact"},
	ClockNext: {},
}

// what a rest takes, when the clock has an exact time to move on from
var restClockMinutes = map[string]int{RestShort: 60, RestLong: 8 * 60}

// ClockView is the clock as the API returns it (VttClock).
type ClockView struct {
	Day    int  `json:"day"`
	Minute int  `json:"minute"`
	Exact  bool `json:"exact"`
	// the part of the day it's in, by the campaign's names
	Part string `json:"part"`
}

type clockChangedPayload struct {
	Clock ClockView `json:"clock"`
	// what it went past, each once: [{kind: dawn, dusk or midnight, day}]
	Passed []clock.Passed `json:"passed"`
}

func clockView(play access.Play, day, minute int, exact bool) ClockView {
	return ClockView{Day: day, Minute: minute, Exact: exact, Part: clock.At(play.DayParts, minute).Name}
}

// campaignClock is the clock as stored, or where one never set is.
func campaignClock(ctx context.Context, q *db.Queries, play access.Play, campaignID uuid.UUID) (ClockView, error) {
	row, err := q.CampaignClock(ctx, campaignID)
	if errors.Is(err, pgx.ErrNoRows) {
		return clockView(play, 1, clock.StartMinute, false), nil
	}
	if err != nil {
		return ClockView{}, err
	}
	return clockView(play, int(row.Day), int(row.Minute), row.Exact), nil
}

func (c *command) requireClockDM() error {
	if c.who.Role != access.DM {
		return httpx.Forbidden("only the campaign's DMs move its clock")
	}
	return nil
}

// setWorldClock: a day, a quarter hour, and whether it's an exact time or only the part of the day it starts.
func (c *command) setWorldClock() ([]Event, error) {
	if err := c.requireClockDM(); err != nil {
		return nil, err
	}
	before, err := campaignClock(c.ctx, c.q, c.who.Play, c.scene.CampaignID)
	if err != nil {
		return nil, err
	}
	day, minute, exact := before.Day, before.Minute, before.Exact
	if _, err := c.f.decode("day", &day, false); err != nil {
		return nil, err
	}
	if _, err := c.f.decode("minute", &minute, false); err != nil {
		return nil, err
	}
	if _, err := c.f.decode("exact", &exact, false); err != nil {
		return nil, err
	}
	if day < 1 || day > clock.MaxDay {
		return nil, httpx.Unprocessable("day must be 1 to %d", clock.MaxDay)
	}
	if !clock.QuarterHour(minute) {
		return nil, httpx.Unprocessable("minute must be a quarter hour, 0 to 1425")
	}
	return c.moveWorldClock(before, day, minute, exact)
}

// nextWorldClock: on to the start of the next part of the day.
func (c *command) nextWorldClock() ([]Event, error) {
	if err := c.requireClockDM(); err != nil {
		return nil, err
	}
	before, err := campaignClock(c.ctx, c.q, c.who.Play, c.scene.CampaignID)
	if err != nil {
		return nil, err
	}
	next := clock.Next(c.who.Play.DayParts, clock.Time{Day: before.Day, Minute: before.Minute})
	if next.Day > clock.MaxDay {
		return nil, httpx.Unprocessable("the clock stops at day %d", clock.MaxDay)
	}
	return c.moveWorldClock(before, next.Day, next.Minute, before.Exact)
}

// restWorldClock: a DM's rest moves an exact clock on by what the rest takes; a clock at a part of the day stays.
func (c *command) restWorldClock(kind string) ([]Event, error) {
	if c.who.Role != access.DM {
		return nil, nil
	}
	before, err := campaignClock(c.ctx, c.q, c.who.Play, c.scene.CampaignID)
	if err != nil || !before.Exact {
		return nil, err
	}
	after := clock.Time{Day: before.Day, Minute: before.Minute}.Add(restClockMinutes[kind])
	if after.Day > clock.MaxDay {
		return nil, nil
	}
	return c.moveWorldClock(before, after.Day, after.Minute, true)
}

func (c *command) moveWorldClock(before ClockView, day, minute int, exact bool) ([]Event, error) {
	if before.Day == day && before.Minute == minute && before.Exact == exact {
		return nil, nil
	}
	if err := c.q.SetCampaignClock(c.ctx, db.SetCampaignClockParams{CampaignID: c.scene.CampaignID, Day: int32(day),
		Minute: int16(minute), Exact: exact, By: c.userID}); err != nil {
		return nil, err
	}
	passed := clock.Passing(c.who.Play.DayParts, clock.Time{Day: before.Day, Minute: before.Minute},
		clock.Time{Day: day, Minute: minute})
	if passed == nil {
		passed = []clock.Passed{}
	}
	to := clockView(c.who.Play, day, minute, exact)
	e, err := appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, draft{typ: ClockChanged,
		audience: AudienceAll, payload: clockChangedPayload{Clock: to, Passed: passed}})
	if err != nil {
		return nil, err
	}
	if err := c.logClock(to); err != nil {
		return nil, err
	}
	recharged, err := c.rechargeOnClock(passed)
	return append([]Event{e}, recharged...), err
}
