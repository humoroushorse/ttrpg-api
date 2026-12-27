package dice

import "math"

// Spread is what an expression can come to: its lowest and highest totals, and its average (exact, not sampled).
// Rolls entered from real dice are checked against it and keep it, so a player's rolls can be compared with what
// their dice should give.
type Spread struct {
	Min     int     `json:"min"`
	Max     int     `json:"max"`
	Average float64 `json:"average"`
}

// SpreadOf is the spread of e rolled with mode, as Roll would roll it: advantage or disadvantage on its one d20.
// Every reference needs its value (Resolve first).
func SpreadOf(e Expression, mode string) (Spread, error) {
	twice := -1
	switch mode {
	case "", Normal:
	case Advantage, Disadvantage:
		if twice = e.AdvantageD20(); twice < 0 {
			return Spread{}, fail("Advantage and disadvantage need a d20 to roll twice")
		}
	default:
		return Spread{}, fail("mode must be normal, advantage or disadvantage")
	}
	var out Spread
	for i, t := range e {
		if !t.IsDice() {
			if t.Value == nil {
				return Spread{}, fail("@%s has no value here", t.Ref)
			}
			out.Min += t.Sign * *t.Value
			out.Max += t.Sign * *t.Value
			out.Average += float64(t.Sign * *t.Value)
			continue
		}
		count, keep, kept := t.Count, t.Keep, t.KeepCount
		termMode := t.Mode
		if i == twice {
			termMode = mode
		}
		if termMode != "" {
			count, keep, kept = t.Count+1, KeepHighest, 1
			if termMode == Disadvantage {
				keep = KeepLowest
			}
		}
		if keep == "" || kept >= count {
			kept = count
		}
		low, high, average := kept, kept*t.Sides, keptAverage(count, t.Sides, keep, kept)
		if t.Sign < 0 {
			low, high, average = -high, -low, -average
		}
		out.Min += low
		out.Max += high
		out.Average += average
	}
	return out, nil
}

// Doubled is e with every die rolled twice as many times: a critical hit's damage.
func (e Expression) Doubled() Expression {
	out := make(Expression, len(e))
	for i, t := range e {
		if t.IsDice() {
			t.Count *= 2
			if t.Keep != "" {
				t.KeepCount *= 2
			}
		}
		out[i] = t
	}
	return out
}

// keptAverage is the average sum of the kept dice of count dice with sides faces: all of them, the highest kept, or
// the lowest. The j-th highest of n dice is at least x when at least j of them are, so its average is the sum over x
// of that chance (and likewise for the lowest).
func keptAverage(count, sides int, keep string, kept int) float64 {
	if keep == "" || kept >= count {
		return float64(count) * float64(sides+1) / 2
	}
	total := 0.0
	for j := 1; j <= kept; j++ {
		for x := 1; x <= sides; x++ {
			if keep == KeepHighest {
				// at least j dice show x or more
				total += atLeast(count, j, float64(sides-x+1)/float64(sides))
			} else {
				// at most j-1 dice show less than x
				total += 1 - atLeast(count, j, float64(x-1)/float64(sides))
			}
		}
	}
	return total
}

// atLeast is the chance that at least k of n tries succeed, each with chance p.
func atLeast(n, k int, p float64) float64 {
	sum := 0.0
	for i := k; i <= n; i++ {
		sum += binomial(n, i) * math.Pow(p, float64(i)) * math.Pow(1-p, float64(n-i))
	}
	return sum
}

func binomial(n, k int) float64 {
	out := 1.0
	for i := 1; i <= k; i++ {
		out = out * float64(n-k+i) / float64(i)
	}
	return out
}
