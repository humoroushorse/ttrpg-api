package tabletop

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// spellRules is the part of a catalog spell's vtt rules the table reads: its targets' count, and what a higher slot
// adds to it.
type spellRules struct {
	Modes []struct {
		Targeting struct {
			Options []struct {
				ID    string `json:"id"`
				Count *struct {
					Kind  string `json:"kind"`
					Value *int   `json:"value"`
				} `json:"count"`
			} `json:"options"`
		} `json:"targeting"`
	} `json:"modes"`
	Scaling []struct {
		By    string `json:"by"`
		From  int    `json:"from"`
		Every int    `json:"every"`
		Ops   []struct {
			Op     string `json:"op"`
			Part   string `json:"part"`
			Amount *int   `json:"amount"`
		} `json:"ops"`
	} `json:"scaling"`
}

// targetCap is how many creatures a spell cast at level affects (Bless at 2nd: 4); false when its rules don't say.
func targetCap(rules []byte, level int) (int, bool) {
	var r spellRules
	if len(rules) == 0 || json.Unmarshal(rules, &r) != nil {
		return 0, false
	}
	capacity, found := 0, false
	for _, mode := range r.Modes {
		for _, o := range mode.Targeting.Options {
			if o.ID == "targets" && o.Count != nil && o.Count.Value != nil &&
				(o.Count.Kind == "up_to" || o.Count.Kind == "exactly") {
				capacity, found = *o.Count.Value, true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		return 0, false
	}
	for _, s := range r.Scaling {
		if s.By != "__CAST_LEVEL" || level <= s.From {
			continue
		}
		every := max(s.Every, 1)
		for _, op := range s.Ops {
			if op.Op == "add_count" && op.Part == "targets" && op.Amount != nil {
				capacity += (level - s.From) / every * *op.Amount
			}
		}
	}
	return capacity, true
}

// joinsHeld: e is the spell its source concentrates on now, so a player who doesn't play the source may add it to
// what they play. Players see only its name, so a name that matches takes the active spell's catalog spell.
func (c *command) joinsHeld(e *Effect) (bool, error) {
	rows, err := c.q.CharacterConcentrationSpells(c.ctx, db.CharacterConcentrationSpellsParams{
		CampaignID: c.scene.CampaignID, CharacterID: *e.SourceCharacterID})
	if err != nil || len(rows) == 0 {
		return false, err
	}
	held := rows[0]
	if e.SpellID == nil && strings.EqualFold(e.Name, held.SpellName) {
		e.SpellID, e.Name = held.SpellID, held.SpellName
	}
	return joinsConcentration(held.SpellID, held.SpellName, *e), nil
}

// checkTargets refuses a player adding another creature to an active spell that affects as many as it can; a DM is
// warned and it goes ahead.
func (c *command) checkTargets(e Effect) error {
	if e.ActiveSpellID == nil || e.SpellID == nil {
		return nil
	}
	rows, err := c.q.CharacterConcentrationSpells(c.ctx, db.CharacterConcentrationSpellsParams{
		CampaignID: c.scene.CampaignID, CharacterID: *e.SourceCharacterID})
	if err != nil || len(rows) == 0 || rows[0].ID != *e.ActiveSpellID {
		return err
	}
	rules, err := c.q.CatalogSpellVtt(c.ctx, *e.SpellID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	capacity, known := targetCap(rules, int(rows[0].Level))
	if !known {
		return nil
	}
	pattern := []byte(fmt.Sprintf(`[{"active_spell_id": %q}]`, e.ActiveSpellID.String()))
	characters, err := c.q.CharactersWithEffect(c.ctx, db.CharactersWithEffectParams{CampaignID: c.scene.CampaignID,
		Pattern: pattern})
	if err != nil {
		return err
	}
	tokens, err := c.q.TokensWithEffect(c.ctx, db.TokensWithEffectParams{CampaignID: c.scene.CampaignID, Pattern: pattern})
	if err != nil {
		return err
	}
	affected := len(characters) + len(tokens)
	if affected < capacity {
		return nil
	}
	message := fmt.Sprintf("%s already affects %d, as many as it can", e.Name, affected)
	if c.targetsPicked > 1 {
		message = fmt.Sprintf("%s affects %d at most", e.Name, capacity)
		if before := affected - c.targetsAdded; before > 0 {
			message += fmt.Sprintf(" and is on %d already", before)
		}
		message += fmt.Sprintf(", and %d were picked", c.targetsPicked)
	}
	if !c.viewer.DM() {
		if c.targetsPicked > 1 {
			message += ", so none of them got it"
		}
		return httpx.Conflict("%s", message)
	}
	if !slices.Contains(c.warnings, message) {
		c.warnings = append(c.warnings, message)
	}
	return nil
}
