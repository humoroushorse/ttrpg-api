ALTER TABLE dnd.character_state ADD COLUMN concentrating_on character varying;
UPDATE dnd.character_state cs SET concentrating_on = a.spell_name
FROM dnd.active_spell a
WHERE a.character_id = cs.character_id AND a.concentration;
DROP INDEX dnd.uq_dnd_active_spell_concentration;
