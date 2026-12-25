-- An active spell keeps the campaign it was cast in (dnd.active_spell.campaign_id, null without one: Alembic
-- c7d2f9a4b1e8). The table reads the campaign from its own part of the spell, which always has one.
CREATE OR REPLACE VIEW dnd_vtt.active_spell_view AS
SELECT s.id, t.campaign_id, s.character_id, s.spell_id, s.spell_name, s.level, s.slot, s.concentration, t.placement,
       s.duration, t.cast_scene_id, t.cast_round, t.cast_combatant_id, s.rounds_left, s.created_at, s.created_by,
       s.updated_at, s.updated_by, t.deadline
FROM dnd.active_spell s
JOIN dnd_vtt.active_spell_table t ON t.active_spell_id = s.id;
