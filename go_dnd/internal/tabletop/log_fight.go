package tabletop

import (
	"fmt"
	"strings"

	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/campaignlog"
)

// logFightEnded: a fight's entries go, and one summary takes their place: its rounds, the game time they took, who
// went down and how many spells were cast. Hidden markers that went down are named to the DMs only, in a second
// entry. A fight that never started its first round leaves no summary.
func (c *command) logFightEnded(f *fight) error {
	spells, removed, err := campaignlog.EndEncounter(c.ctx, c.q.Conn(), f.encounter.ID)
	if err != nil {
		return err
	}
	if lt := c.logBook(); lt != nil && removed > 0 {
		lt.cleared = true
	}
	rounds := int(f.encounter.Round)
	if rounds < 1 {
		return nil
	}
	var down, hidden []string
	for _, cb := range f.combatants {
		tok := f.tokens[cb.TokenID]
		if tok.Play == nil || tok.Play.Current == nil || *tok.Play.Current > 0 {
			continue
		}
		if accessToken(tok).HiddenFromPlayers() {
			hidden = append(hidden, logName(tok, true))
		} else {
			down = append(down, logName(tok, false))
		}
	}
	speaker, err := c.speaker()
	if err != nil {
		return err
	}
	body := fmt.Sprintf("Combat ended after %s (%s of game time).", howMany(rounds, "round"), gameTime(rounds*6))
	if len(down) > 0 {
		body += " Down: " + strings.Join(down, ", ") + "."
	}
	if spells > 0 {
		body += " " + howMany(spells, "spell") + " cast."
	}
	summary := map[string]any{"summary": "combat", "rounds": rounds, "seconds": rounds * 6, "down": down,
		"spells": spells}
	if err := c.writeLog(campaignlog.Draft{Kind: campaignlog.KindCombat, Speaker: speaker, Body: body,
		Payload: summary}); err != nil {
		return err
	}
	if len(hidden) == 0 {
		return nil
	}
	return c.writeLog(campaignlog.Draft{Kind: campaignlog.KindCombat, Audience: campaignfeed.AudienceDMs,
		Speaker: speaker, Body: "Also down, hidden from players: " + strings.Join(hidden, ", ") + ".",
		Payload: map[string]any{"summary": "combat", "down": hidden}})
}

// gameTime: "18 seconds", "1 minute", "2 minutes 6 seconds".
func gameTime(seconds int) string {
	minutes, rest := seconds/60, seconds%60
	switch {
	case minutes == 0:
		return howMany(rest, "second")
	case rest == 0:
		return howMany(minutes, "minute")
	}
	return howMany(minutes, "minute") + " " + howMany(rest, "second")
}
