package tabletop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// A character's own commands from its sheet (DECISIONS.md, "The sheet stands alone"). In a campaign they're the
// table's commands for its campaign. With no campaign, its owner and editors change its play state the way the
// table's commands do, through the same rules (healthChange and apply, withEffect, slotsChange, withUse, spend, rested),
// with no table: no events, no fight, no map, nothing refused for a table's settings. Undo is the sheet's own.

// soloCommandFields are what each takes with no campaign: the table's, but for a marker, a fight and the map.
var soloCommandFields = map[string][]string{
	HealthUpdate: {"character_id", "damage", "heal", "hp_current", "hp_temp", "exhaustion", "death_successes",
		"death_failures", "stable", "critical"},
	EffectAdd: {"character_id", "effect_kind", "condition", "name", "polarity", "key", "concentration",
		"source_character_id", "spell_id", "feature", "choice", "duration_amount", "duration_unit", "visibility"},
	EffectRemove:      {"character_id", "effect_id"},
	ConcentrationDrop: {"character_id"},
	SlotsUpdate:       {"character_id", "slots_used", "pact_slots_used"},
	UseSet:            {"character_id", "use_key", "used"},
	Rest:              {"rest", "character_ids"},
	SpellCast:         {"character_id", "spell_id", "level", "slot", "concentration", "duration_amount", "duration_unit"},
	SpellCancel:       {"active_spell_id"},
	SpellEnd:          {"active_spell_id"},
	// no audience: the sheet's log is for whoever sees the sheet
	DiceRoll:     {"expression", "mode", "purpose", "character_id"},
	SaveRoll:     {"character_id", "save", "mode", "use", "skip", "entered"},
	HealthRevive: {"character_id"},
}

// characterAccess is who the caller is to a live character.
func characterAccess(ctx context.Context, q *db.Queries, id, userID uuid.UUID) (access.Character, error) {
	row, err := q.CharacterAccess(ctx, db.CharacterAccessParams{UserID: userID, CharacterID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return access.Character{}, httpx.NotFound("Character %s not found", id)
	}
	if err != nil {
		return access.Character{}, err
	}
	return access.CharacterFrom(id, userID, row.OwnerID, row.Editor, row.CampaignID, row.CampaignOwnerID,
		row.CampaignRole, row.CampaignSettings).WithPlay(row.CharacterPlay), nil
}

// PostCharacterCommand is POST /characters/{entity_id}/commands: the table's command for a character in a
// campaign; with none, its own.
func (h *TableRoutes) PostCharacterCommand(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	var out seqResult
	err := func() error {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return err
		}
		who, err := characterAccess(ctx, db.New(h.replica), id, userID)
		if err != nil {
			return err
		}
		if who.CampaignID != nil {
			return errInCampaign{campaignID: *who.CampaignID}
		}
		if err := who.Require(access.EditBuild); err != nil {
			return err
		}
		f, err := readFields(r, allCommandFields()...)
		if err != nil {
			return err
		}
		return pgx.BeginFunc(ctx, h.master, func(tx pgx.Tx) error {
			q := db.New(tx)
			if err := q.LockCharacterPlay(ctx, id); err != nil {
				return err
			}
			s := solo{ctx: ctx, q: q, characterID: id, userID: userID, f: f, stats: h.table.stats, spells: h.table.spells,
				rolls: h.table.rolls, dice: who.Dice()}
			state, entry, err := s.run()
			if err != nil {
				return err
			}
			health := state.view(sight{full: true, sheet: true})
			out.State, out.Entry = &health, entry
			return nil
		})
	}()
	var inCampaign errInCampaign
	if errors.As(err, &inCampaign) {
		h.PostVttCommand(w, r, inCampaign.campaignID)
		return
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// SpendOwnEffects removes effects a roll used up from a character with no campaign (playlog.EffectSpender), in
// the roll's transaction.
func (t *Table) SpendOwnEffects(ctx context.Context, tx pgx.Tx, characterID uuid.UUID, ids []uuid.UUID,
	by uuid.UUID) error {
	q := db.New(tx)
	if err := q.LockCharacterPlay(ctx, characterID); err != nil {
		return err
	}
	state, err := loadPlayState(ctx, q, characterID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		state.Effects, _ = withoutEffect(state.Effects, id)
	}
	return saveCharacterPlay(ctx, q, characterID, by, state)
}

// errInCampaign: the character's campaign runs its commands.
type errInCampaign struct{ campaignID uuid.UUID }

func (errInCampaign) Error() string { return "the character is in a campaign" }

// solo is one command on a character with no campaign, in its transaction.
type solo struct {
	ctx         context.Context
	q           *db.Queries
	characterID uuid.UUID
	userID      uuid.UUID
	f           fields
	stats       StatsFunc
	spells      SpellsFunc
	rolls       playlog.BuildFunc
	// who rolls its dice: its own setting (character.play)
	dice string
}

// run checks the command's fields, applies it and saves the character's play state; the state after, and the
// entry a roll wrote in the character's own log.
func (s solo) run() (PlayState, *playlog.Entry, error) {
	var typ string
	if present, err := s.f.decode("type", &typ, false); err != nil || !present {
		return PlayState{}, nil, firstErr(err, httpx.Unprocessable("type: field required"))
	}
	allowed, ok := soloCommandFields[typ]
	if !ok {
		types := make([]string, 0, len(soloCommandFields))
		for t := range soloCommandFields {
			types = append(types, t)
		}
		sort.Strings(types)
		return PlayState{}, nil, httpx.Unprocessable("type: with no campaign, one of %s", strings.Join(types, ", "))
	}
	var extra []string
	for key := range s.f {
		if key != "type" && key != "command_id" && !slices.Contains(allowed, key) {
			extra = append(extra, key)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		return PlayState{}, nil, httpx.Unprocessable("%s doesn't take %s with no campaign", typ,
			strings.Join(extra, ", "))
	}
	if err := s.namesItself(typ); err != nil {
		return PlayState{}, nil, err
	}
	before, err := loadPlayState(s.ctx, s.q, s.characterID)
	if err != nil {
		return PlayState{}, nil, err
	}
	if typ == DiceRoll { // nothing on the character changes
		entry, err := s.rollDice()
		if err != nil {
			return PlayState{}, nil, err
		}
		return before, &entry, nil
	}
	if typ == SaveRoll {
		after, entry, err := s.rollSave(before)
		if err != nil {
			return PlayState{}, nil, err
		}
		return after, &entry, saveCharacterPlay(s.ctx, s.q, s.characterID, s.userID, after)
	}
	var after PlayState
	switch typ {
	case HealthUpdate:
		after, err = s.health(before)
	case HealthRevive:
		after, err = s.revive(before)
	case EffectAdd:
		after, err = s.addEffect(before)
	case EffectRemove:
		after, err = s.removeEffect(before)
	case ConcentrationDrop:
		after, err = s.endConcentration(before, nil)
	case SlotsUpdate:
		after, err = s.f.slotsChange(before)
	case UseSet:
		after, err = s.setUse(before)
	case Rest:
		after, err = s.rest(before)
	case SpellCast:
		after, err = s.cast(before)
	case SpellCancel, SpellEnd:
		after, err = s.endSpell(before, typ == SpellCancel)
	}
	if err != nil {
		return PlayState{}, nil, err
	}
	if err := s.noteLife(before, after); err != nil {
		return PlayState{}, nil, err
	}
	return after, nil, saveCharacterPlay(s.ctx, s.q, s.characterID, s.userID, after)
}

// namesItself: a command names the character itself (character_id, or rest's character_ids), when it names one.
func (s solo) namesItself(typ string) error {
	if typ == Rest {
		var ids []uuid.UUID
		if present, err := s.f.decode("character_ids", &ids, false); err != nil || !present {
			return firstErr(err, httpx.Unprocessable("character_ids: field required"))
		}
		if len(ids) != 1 || ids[0] != s.characterID {
			return httpx.Unprocessable("character_ids: with no campaign, only the character itself")
		}
		return nil
	}
	var id uuid.UUID
	if present, err := s.f.decode("character_id", &id, false); err != nil {
		return err
	} else if present && id != s.characterID {
		return httpx.Unprocessable("character_id: with no campaign, only the character itself")
	}
	return nil
}

func (s solo) sheetStats() (*CharacterStats, error) {
	if s.stats == nil {
		return nil, nil
	}
	stats, err := s.stats(s.ctx, s.characterID)
	return &stats, err
}

// health is health.update: its maximum and armor class are its sheet's, as at the table.
func (s solo) health(before PlayState) (PlayState, error) {
	ch, err := s.f.healthChange(false)
	if err != nil {
		return before, err
	}
	stats, err := s.sheetStats()
	if err != nil || stats == nil {
		return before, firstErr(err, errors.New("no sheet numbers (Table.SetCharacterStats wasn't called)"))
	}
	state := before
	ac := int32(max(stats.ArmorClass, 0))
	state.ArmorClass = &ac
	return state.apply(ch, int32(max(stats.MaxHP, 1)), stats.Edition)
}

// addEffect is effect.add on itself: only it can be the source, and a concentration effect is its own concentration.
func (s solo) addEffect(before PlayState) (PlayState, error) {
	var source *uuid.UUID
	if _, err := s.f.decode("source_character_id", &source, true); err != nil {
		return before, err
	}
	if source != nil && *source != s.characterID {
		return before, httpx.Unprocessable("source_character_id: with no campaign, only the character itself")
	}
	e, err := s.f.readEffect(false, s.userID, map[uuid.UUID]bool{s.characterID: true})
	if err != nil {
		return before, err
	}
	level := int16(0)
	if e.SpellID != nil {
		spell, err := s.q.CatalogSpellForCast(s.ctx, *e.SpellID)
		if errors.Is(err, pgx.ErrNoRows) {
			return before, httpx.Unprocessable("spell_id: no such spell")
		} else if err != nil {
			return before, err
		}
		level = int16(spell.Level)
	}
	all := func(Effect) bool { return true }
	if x := repeated(before.Effects, e, all); x != nil && e.Concentration && x.Concentration {
		return before, httpx.Conflict("it already has %s, kept up by its concentration", x.Name)
	}
	state := before
	if e.Concentration {
		if state, err = s.concentrate(state, &e, level); err != nil {
			return before, err
		}
	}
	list, err := withEffect(state.Effects, e)
	if err != nil {
		return before, err
	}
	state.Effects = list
	return state, nil
}

// concentrate puts e on its concentration (e.ActiveSpellID): the active spell it concentrates on when e is that
// spell's, else a new one cast at level with no slot, once the one before has ended with what it held up.
func (s solo) concentrate(before PlayState, e *Effect, level int16) (PlayState, error) {
	rows, err := s.q.SoloConcentrationSpell(s.ctx, s.characterID)
	if err != nil {
		return before, err
	}
	if len(rows) > 0 && joinsConcentration(rows[0].SpellID, rows[0].SpellName, *e) {
		e.ActiveSpellID = &rows[0].ID
		return before, nil
	}
	after, err := s.endConcentration(before, nil)
	if err != nil {
		return before, err
	}
	var duration []byte
	if e.Duration != nil {
		if duration, err = json.Marshal(e.Duration); err != nil {
			return before, err
		}
	}
	row, err := s.q.AddSoloActiveSpell(s.ctx, db.AddSoloActiveSpellParams{CharacterID: s.characterID,
		SpellID: e.SpellID, SpellName: e.Name, Level: level, Slot: SlotNone, Concentration: true, Duration: duration,
		By: s.userID})
	if err != nil {
		return before, err
	}
	e.ActiveSpellID = &row.ID
	after.ConcentratingOn = &e.Name
	after.ConcentrationSaveDC = nil // a new concentration: the old one's save is moot
	return after, nil
}

func (s solo) removeEffect(before PlayState) (PlayState, error) {
	var id uuid.UUID
	if present, err := s.f.decode("effect_id", &id, false); err != nil || !present {
		return before, firstErr(err, httpx.Unprocessable("effect_id: field required"))
	}
	list, removed := withoutEffect(before.Effects, id)
	if removed == nil {
		return before, httpx.NotFound("Effect %s not found", id)
	}
	after := before
	after.Effects = list
	return after, nil
}

// endConcentration: its concentration ends (but for the active spell keep; nil ends it whatever it's on), with the
// effects and the spells it held up.
func (s solo) endConcentration(before PlayState, keep *uuid.UUID) (PlayState, error) {
	after := before
	after.Effects = slices.DeleteFunc(slices.Clone(before.Effects), func(e Effect) bool {
		return heldBy(e, s.characterID, keep)
	})
	spells, err := s.q.SoloActiveSpells(s.ctx, s.characterID)
	if err != nil {
		return before, err
	}
	var ending []uuid.UUID
	for _, row := range spells {
		if row.Concentration && (keep == nil || row.ID != *keep) {
			ending = append(ending, row.ID)
		}
	}
	if len(ending) > 0 {
		if err := s.q.RemoveSoloActiveSpells(s.ctx, db.RemoveSoloActiveSpellsParams{Ids: ending,
			CharacterID: s.characterID}); err != nil {
			return before, err
		}
	}
	if keep == nil {
		after.ConcentratingOn = nil
	}
	return after, nil
}

func (s solo) setUse(before PlayState) (PlayState, error) {
	key, used, err := s.f.useChange()
	if err != nil {
		return before, err
	}
	limits, err := s.limits()
	if err != nil {
		return before, err
	}
	return withUse(before, key, used, limits)
}

// limits are its limited uses as its sheet has them; nil when sheets can't be read.
func (s solo) limits() ([]LimitedUse, error) {
	if s.spells == nil {
		return nil, nil
	}
	have, err := s.spells(s.ctx, s.characterID)
	if err != nil {
		return nil, err
	}
	limited, _ := limitedUses(have, nil)
	return limited, nil
}

// rest is rest on itself: slots and uses back as at the table, and its spells with no more time left than the rest
// takes end.
func (s solo) rest(before PlayState) (PlayState, error) {
	var kind string
	if present, err := s.f.decode("rest", &kind, false); err != nil || !present {
		return before, firstErr(err, httpx.Unprocessable("rest: field required, short or long"))
	}
	if err := oneOf("rest", kind, RestShort, RestLong); err != nil {
		return before, err
	}
	after := rested(before, kind)
	if len(before.UsesUsed) > 0 {
		limits, err := s.limits()
		if err != nil {
			return before, err
		}
		after.UsesUsed = restedUses(before.UsesUsed, limits, kind)
	}
	spells, err := s.q.SoloActiveSpells(s.ctx, s.characterID)
	if err != nil {
		return before, err
	}
	var over []uuid.UUID
	for _, row := range spells {
		if left, ends := soloMinutesLeft(row); ends && left <= restMinutes[kind] {
			over = append(over, row.ID)
			if row.Concentration {
				if after, err = s.endConcentration(after, nil); err != nil {
					return before, err
				}
			}
		}
	}
	if len(over) > 0 {
		err = s.q.RemoveSoloActiveSpells(s.ctx, db.RemoveSoloActiveSpellsParams{Ids: over, CharacterID: s.characterID})
	}
	return after, err
}
