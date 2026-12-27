package tabletop

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// cast is spell.cast with no campaign: the slot it spends (none allowed, whoever casts), its concentration, and a
// spell that lasts kept going (no area, no fight's clock).
func (s solo) cast(before PlayState) (PlayState, error) {
	var spellID uuid.UUID
	if present, err := s.f.decode("spell_id", &spellID, false); err != nil || !present {
		return before, firstErr(err, httpx.Unprocessable("spell_id: field required"))
	}
	spell, err := s.q.CatalogSpellForCast(s.ctx, spellID)
	if errors.Is(err, pgx.ErrNoRows) {
		return before, httpx.Unprocessable("spell_id: no such spell")
	}
	if err != nil {
		return before, err
	}
	level := int(spell.Level)
	if _, err := s.f.decode("level", &level, false); err != nil {
		return before, err
	}
	if level < int(spell.Level) || level > 9 || (spell.Level == 0 && level != 0) {
		return before, httpx.Unprocessable("level: %d to 9 for %s", spell.Level, spell.Name)
	}
	slot := SlotSpell
	if level == 0 {
		slot = SlotNone
	}
	if _, err := s.f.decode("slot", &slot, false); err != nil {
		return before, err
	}
	var concentration bool
	if _, err := s.f.decode("concentration", &concentration, false); err != nil {
		return before, err
	}
	duration, err := s.f.readDuration()
	if err != nil {
		return before, err
	}
	stats, err := s.sheetStats()
	if err != nil {
		return before, err
	}
	after, err := spend(before, stats, slot, level)
	if err != nil {
		return before, err
	}
	if concentration {
		// the concentration before goes, with what it held up
		if after, err = s.endConcentration(after, ""); err != nil {
			return before, err
		}
		after.ConcentratingOn = &spell.Name
		after.ConcentrationSaveDC = nil // a new concentration: the old one's save is moot
	}
	if instantaneous(spell.DurationKind) && !concentration {
		return after, nil
	}
	var raw []byte
	if duration != nil {
		if raw, err = json.Marshal(duration); err != nil {
			return before, err
		}
	}
	_, err = s.q.AddSoloActiveSpell(s.ctx, db.AddSoloActiveSpellParams{CharacterID: s.characterID, SpellID: &spellID,
		SpellName: spell.Name, Level: int16(level), Slot: slot, Concentration: concentration, Duration: raw,
		By: s.userID})
	return after, err
}

// endSpell is spell.end, or spell.cancel (taken back: its slot given back), of one of its spells going.
func (s solo) endSpell(before PlayState, cancel bool) (PlayState, error) {
	var id uuid.UUID
	if present, err := s.f.decode("active_spell_id", &id, false); err != nil || !present {
		return before, firstErr(err, httpx.Unprocessable("active_spell_id: field required"))
	}
	spells, err := s.q.SoloActiveSpells(s.ctx, s.characterID)
	if err != nil {
		return before, err
	}
	var row *db.DndActiveSpell
	for i := range spells {
		if spells[i].ID == id {
			row = &spells[i]
		}
	}
	if row == nil {
		return before, httpx.NotFound("Active spell %s not found", id)
	}
	after := before
	if cancel {
		after = refund(after, row.Slot, int(row.Level))
	}
	if row.Concentration && after.ConcentratingOn != nil && *after.ConcentratingOn == row.SpellName {
		// its concentration ends with it, and that removes the spell too
		return s.endConcentration(after, "")
	}
	err = s.q.RemoveSoloActiveSpells(s.ctx, db.RemoveSoloActiveSpellsParams{Ids: []uuid.UUID{id},
		CharacterID: s.characterID})
	return after, err
}

// soloDuration is a spell's duration as it was cast; nil without one.
func soloDuration(row db.DndActiveSpell) *Duration {
	var d Duration
	if len(row.Duration) == 0 || json.Unmarshal(row.Duration, &d) != nil || d.Amount == 0 {
		return nil
	}
	return &d
}

// soloMinutesLeft is the time a spell going with no campaign has left, for a rest (spellMinutesLeft's rule).
func soloMinutesLeft(row db.DndActiveSpell) (int, bool) {
	if row.RoundsLeft != nil {
		return (int(*row.RoundsLeft) + 9) / 10, true
	}
	d := soloDuration(row)
	if d == nil {
		return 0, false
	}
	switch d.Unit {
	case "rounds":
		return (d.Amount + 9) / 10, true
	case "minutes":
		return d.Amount, true
	case "hours":
		return d.Amount * 60, true
	case "days":
		return d.Amount * 24 * 60, true
	}
	return 0, false
}

func soloSpellRecord(row db.DndActiveSpell) ActiveSpellRecord {
	return ActiveSpellRecord{ID: row.ID, CharacterID: row.CharacterID, SpellID: row.SpellID, SpellName: row.SpellName,
		Level: row.Level, Slot: row.Slot, Concentration: row.Concentration, Placement: PlacementNone,
		Duration: soloDuration(row), RoundsLeft: row.RoundsLeft, AreaIDs: []uuid.UUID{},
		CastAt: row.CreatedAt.Time.UTC()}
}

// ReadCharacterPlay is GET /characters/{entity_id}/play: the character's card at its campaign's table, or with no
// campaign its own: in full for its owner and editors, the effects and how it's doing for whoever else sees its sheet.
func (h *TableRoutes) ReadCharacterPlay(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	out, campaignID, err := func() (characterCard, *uuid.UUID, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return characterCard{}, nil, err
		}
		q := db.New(h.replica)
		who, err := characterAccess(ctx, q, id, userID)
		if err != nil || who.CampaignID != nil {
			return characterCard{}, who.CampaignID, err
		}
		if err := who.Require(access.ViewSheet); err != nil {
			return characterCard{}, nil, err
		}
		full := who.Can(access.EditBuild)
		play, err := loadPlayState(ctx, q, id)
		if err != nil {
			return characterCard{}, nil, err
		}
		out := characterCard{CharacterID: id, CanEdit: full, CanViewSheet: true, CanCastWithoutSlot: full,
			CanRevive: full, Dice: who.Dice()}
		if h.table.stats != nil {
			stats, err := h.table.stats(ctx, id)
			if err != nil {
				return characterCard{}, nil, err
			}
			// the sheet's numbers now, kept on its state at its next change
			maxHP, ac := int32(max(stats.MaxHP, 1)), int32(max(stats.ArmorClass, 0))
			play.Max, play.ArmorClass, out.Stats = &maxHP, &ac, &stats
			if play.Current != nil && *play.Current >= maxHP {
				play.Current = nil
			}
		}
		out.Health = play.view(sight{full: full, sheet: true})
		if full {
			rows, err := q.SoloActiveSpells(ctx, id)
			if err != nil {
				return characterCard{}, nil, err
			}
			out.ActiveSpells = make([]ActiveSpellRecord, len(rows))
			for i, row := range rows {
				out.ActiveSpells[i] = soloSpellRecord(row)
			}
		}
		return out, nil, nil
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	if campaignID != nil {
		h.ReadVttCharacter(w, r, *campaignID, id, api.ReadVttCharacterParams{})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
