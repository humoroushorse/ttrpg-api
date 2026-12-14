-- An active spell's clock in a fight (docs/vtt/lld-dnd.md, "Casting from the sheet and active spells", durations):
-- the deadline it counts down to, as an effect's ({encounter_id, round, combatant_id, at}); rounds_left keeps what's
-- left once the fight ends.
ALTER TABLE dnd_vtt.active_spell
    ADD COLUMN deadline jsonb,
    ADD CONSTRAINT ck_active_spell_deadline CHECK (jsonb_typeof(deadline) = 'object');
