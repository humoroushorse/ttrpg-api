// Package clock is a campaign's time in its world (docs/vtt/lld-dnd.md, "Clock"): days counted from 1, the time in
// minutes after midnight in quarter hours, and the parts of the day a campaign names (Dawn, Twilight, its own). It
// knows nothing of storage, so the table and the campaign settings both use it.
package clock

import (
	"fmt"
	"slices"
	"strings"
)

const (
	MinutesPerDay = 24 * 60
	// times go in quarter hours
	Step     = 15
	MaxDay   = 100_000
	MaxParts = 12
	// a part's name, in characters
	MaxName = 40
	// where a clock never set is: day 1, morning
	StartMinute = 7 * 60
)

// A part's role: items that recharge at dawn or dusk do so as the clock reaches the start of the part holding it.
const (
	RoleDawn = "dawn"
	RoleDusk = "dusk"
)

// Kinds of time passed, for recharges: dawn, dusk (the parts with those roles) and midnight (always 00:00).
const (
	PassedDawn     = "dawn"
	PassedDusk     = "dusk"
	PassedMidnight = "midnight"
)

// Part is a part of the day, from Start (minutes after midnight) to the next part's.
type Part struct {
	Name  string `json:"name"`
	Start int    `json:"start"`
	Role  string `json:"role,omitempty"`
}

// DefaultParts are Earth's hours, with Twilight after Dusk.
func DefaultParts() []Part {
	return []Part{
		{Name: "Midnight", Start: 0},
		{Name: "Dawn", Start: 5 * 60, Role: RoleDawn},
		{Name: "Morning", Start: 7 * 60},
		{Name: "Midday", Start: 11 * 60},
		{Name: "Afternoon", Start: 13 * 60},
		{Name: "Dusk", Start: 17 * 60, Role: RoleDusk},
		{Name: "Twilight", Start: 18 * 60},
		{Name: "Evening", Start: 19 * 60},
		{Name: "Night", Start: 22 * 60},
	}
}

// QuarterHour is whether minute is a time the clock can show.
func QuarterHour(minute int) bool { return minute >= 0 && minute < MinutesPerDay && minute%Step == 0 }

// Check is what's wrong with a campaign's parts, worded for its DM; nil when they'll do. They come back sorted by
// start, names trimmed.
func Check(parts []Part) ([]Part, error) {
	if len(parts) == 0 || len(parts) > MaxParts {
		return nil, fmt.Errorf("1 to %d parts of the day", MaxParts)
	}
	out := make([]Part, len(parts))
	names := map[string]bool{}
	starts := map[int]bool{}
	roles := map[string]bool{}
	for i, p := range parts {
		p.Name = strings.TrimSpace(p.Name)
		switch {
		case p.Name == "" || len([]rune(p.Name)) > MaxName:
			return nil, fmt.Errorf("each part needs a name of 1 to %d characters", MaxName)
		case names[strings.ToLower(p.Name)]:
			return nil, fmt.Errorf("two parts are called %s", p.Name)
		case !QuarterHour(p.Start):
			return nil, fmt.Errorf("%s starts on a quarter hour, 00:00 to 23:45", p.Name)
		case starts[p.Start]:
			return nil, fmt.Errorf("two parts start at %s", Format(p.Start))
		case p.Role != "" && p.Role != RoleDawn && p.Role != RoleDusk:
			return nil, fmt.Errorf("%s's role is dawn, dusk or none", p.Name)
		case p.Role != "" && roles[p.Role]:
			return nil, fmt.Errorf("only one part is %s", p.Role)
		}
		names[strings.ToLower(p.Name)], starts[p.Start] = true, true
		if p.Role != "" {
			roles[p.Role] = true
		}
		out[i] = p
	}
	slices.SortFunc(out, func(a, b Part) int { return a.Start - b.Start })
	return out, nil
}

// Format is "05:00".
func Format(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }

// At is the part minute is in: the last to start by then, or before the first, the day's last (it runs past
// midnight). parts are sorted by start.
func At(parts []Part, minute int) Part {
	if len(parts) == 0 {
		return Part{}
	}
	at := parts[len(parts)-1]
	for _, p := range parts {
		if p.Start <= minute {
			at = p
		}
	}
	return at
}

// Time is a day and a minute of it.
type Time struct {
	Day    int
	Minute int
}

func (t Time) total() int { return t.Day*MinutesPerDay + t.Minute }

func fromTotal(total int) Time {
	return Time{Day: total / MinutesPerDay, Minute: total % MinutesPerDay}
}

// Add is t moved on by minutes.
func (t Time) Add(minutes int) Time { return fromTotal(t.total() + minutes) }

// Next is the start of the part after the one t is in: later today, or the first tomorrow.
func Next(parts []Part, t Time) Time {
	for _, p := range parts {
		if p.Start > t.Minute {
			return Time{Day: t.Day, Minute: p.Start}
		}
	}
	if len(parts) == 0 {
		return t
	}
	return Time{Day: t.Day + 1, Minute: parts[0].Start}
}

// Passed is a dawn, dusk or midnight the clock went past, on the day it was.
type Passed struct {
	Kind string `json:"kind"`
	Day  int    `json:"day"`
}

// Passing is each dawn, dusk and midnight from just after from to to: once each, the latest, however many days went
// by (a recharge is once, not once a day). Nothing when the clock went back or stayed.
func Passing(parts []Part, from, to Time) []Passed {
	if to.total() <= from.total() {
		return nil
	}
	moments := []Passed{{Kind: PassedMidnight}}
	minutes := []int{0}
	for _, p := range parts {
		if p.Role == RoleDawn || p.Role == RoleDusk {
			moments = append(moments, Passed{Kind: p.Role})
			minutes = append(minutes, p.Start)
		}
	}
	var out []Passed
	for i, moment := range moments {
		day := to.Day
		if to.Minute < minutes[i] {
			day--
		}
		if (Time{Day: day, Minute: minutes[i]}).total() > from.total() {
			moment.Day = day
			out = append(out, moment)
		}
	}
	return out
}
