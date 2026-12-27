package playlog

import (
	"fmt"
	"slices"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

// Rolls with real dice (docs/audit-2026-12.md, part 2c-3): when the campaign's play.dice is players, or with no
// campaign the character's own, a sheet roll may carry what the player rolled at the table instead of the server
// rolling it. Only the total is told, so the entry keeps the expression unrolled, what it can come to, and a note for
// the DM when the total only fits a critical hit.

// Where a roll's numbers came from (RollPayload.Origin). An entry written before origins existed is the server's.
const (
	OriginServer  = "server"
	OriginEntered = "entered"
)

// An entered save's outcome, when the player knows only that (Entered.Outcome).
const (
	OutcomePassed = "passed"
	OutcomeFailed = "failed"
)

// Entered is a roll made with real dice, as the player tells it: its total, and whether the d20 that counted came up
// 20 or 1; or, for a save, only whether it passed.
type Entered struct {
	Total *int `json:"total"`
	// 20 or 1: the d20 that counted; 0 when not said
	Natural int    `json:"natural,omitempty"`
	Outcome string `json:"outcome,omitempty"`
}

// AllowEntered refuses entered dice unless the dice setting that applies lets players roll their own.
func AllowEntered(entered *Entered, diceSetting string, inCampaign bool) error {
	if entered == nil || diceSetting == access.DicePlayers {
		return nil
	}
	if inCampaign {
		return httpx.Unprocessable("entered: this campaign's dice are rolled by the app (its play settings)")
	}
	return httpx.Unprocessable("entered: this character's dice are rolled by the app (Dice on its sheet)")
}

// Enter checks what the player rolled against the roll built for kind (its d20's mode; damage that's a critical
// hit's) and writes it into p: the expression unrolled, the total or outcome as told, the expression's spread, a
// critical hit's for damage that isn't one, and the DM's note. A total no reading allows is a 422 saying the range.
func Enter(p *RollPayload, kind string, expression dice.Expression, mode string, critical bool, e Entered) error {
	if kind == sheetroll.KindDamage || mode == "" {
		mode = dice.Normal
	}
	spread, err := dice.SpreadOf(expression, mode)
	if err != nil {
		return DiceError(err)
	}
	if kind == sheetroll.KindDamage {
		// damage is never below 0
		spread.Min, spread.Max = max(spread.Min, 0), max(spread.Max, 0)
	}
	p.Origin, p.Expression, p.Mode, p.Terms, p.Expected = OriginEntered, expression.String(), mode, expression, &spread
	if e.Outcome != "" {
		return enterOutcome(p, kind, e)
	}
	if e.Total == nil {
		return httpx.Unprocessable("entered.total: the total rolled (or for a save, outcome passed or failed)")
	}
	total := *e.Total
	if kind == sheetroll.KindDamage {
		return enterDamage(p, expression, spread, critical, total, e.Natural)
	}
	low, high := spread.Min, spread.Max
	switch e.Natural {
	case 0:
		if total < low || total > high {
			return httpx.Unprocessable("entered.total: %d to %d for %s", low, high, plain(expression))
		}
	case 1, 20:
		at := expression.AdvantageD20()
		if at < 0 {
			return httpx.Unprocessable("entered.natural: this roll has no d20")
		}
		rest, err := dice.SpreadOf(slices.Delete(slices.Clone(expression), at, at+1), dice.Normal)
		if err != nil {
			return DiceError(err)
		}
		low, high = e.Natural+rest.Min, e.Natural+rest.Max
		if total < low || total > high {
			return httpx.Unprocessable("entered.total: with a natural %d, %d to %d for %s", e.Natural, low, high,
				plain(expression))
		}
	default:
		return httpx.Unprocessable("entered.natural: 20 or 1, or left out")
	}
	p.Total, p.Natural = total, e.Natural
	return nil
}

func enterOutcome(p *RollPayload, kind string, e Entered) error {
	switch {
	case kind != sheetroll.KindSave && kind != sheetroll.KindDeath:
		return httpx.Unprocessable("entered.outcome: only a save is passed or failed; give the total")
	case e.Outcome != OutcomePassed && e.Outcome != OutcomeFailed:
		return httpx.Unprocessable("entered.outcome: passed or failed")
	case e.Total != nil || e.Natural != 0:
		return httpx.Unprocessable("entered: a total or an outcome, not both")
	}
	p.Outcome = e.Outcome
	return nil
}

// enterDamage takes a damage total: up to a critical hit's most even when the attack wasn't one, with a note for the
// DM past the most without one.
func enterDamage(p *RollPayload, expression dice.Expression, spread dice.Spread, critical bool, total, natural int) error {
	if natural != 0 {
		return httpx.Unprocessable("entered.natural: damage has no d20")
	}
	if critical {
		if total < spread.Min || total > spread.Max {
			return httpx.Unprocessable("entered.total: %d to %d for %s (a critical hit's)", spread.Min, spread.Max,
				plain(expression))
		}
		p.Total = total
		return nil
	}
	crit, err := dice.SpreadOf(expression.Doubled(), dice.Normal)
	if err != nil {
		return DiceError(err)
	}
	crit.Min, crit.Max = max(crit.Min, 0), max(crit.Max, 0)
	if total < spread.Min || total > crit.Max {
		return httpx.Unprocessable("entered.total: %d to %d for %s (up to %d with a critical hit)", spread.Min,
			spread.Max, plain(expression), crit.Max)
	}
	p.Total, p.ExpectedCritical = total, &crit
	if total > spread.Max {
		p.Note = fmt.Sprintf("Above %d, the most %s rolls without a critical hit; a critical hit rolls up to %d",
			spread.Max, plain(expression), crit.Max)
	}
	return nil
}

// EnteredBody is an entered roll as text, for screen readers and as the card's fallback: "Stealth check: entered 17
// (1d20 + 5)", "Longsword attack: entered 25, a natural 20 (1d20 + 5)", "Dexterity save: entered passed".
func EnteredBody(purpose string, p RollPayload) string {
	if p.Outcome != "" {
		return fmt.Sprintf("%s: entered %s", purpose, p.Outcome)
	}
	natural := ""
	if p.Natural != 0 {
		natural = fmt.Sprintf(", a natural %d", p.Natural)
	}
	return fmt.Sprintf("%s: entered %d%s (%s)", purpose, p.Total, natural, plain(p.Terms))
}

// plain is the expression as text without its terms' labels: "1d20 + 5 + 1d4", for a sentence.
func plain(e dice.Expression) string {
	out := make(dice.Expression, len(e))
	for i, t := range e {
		t.Label = ""
		out[i] = t
	}
	return out.String()
}
