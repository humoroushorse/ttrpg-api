-- Mirror of py_dnd's Alembic revision a9c4e7b2d5f8 (modifier target names).
UPDATE dnd.character_modifier SET target = CASE
    WHEN target = 'saving_throw' THEN 'save.all'
    WHEN target LIKE 'saving_throw:%' THEN 'save.' || substr(target, 14)
    WHEN target LIKE 'ability_check:%' THEN 'skill.' || substr(target, 15)
    ELSE replace(target, ':', '.')
END
WHERE target = 'saving_throw'
    OR target ~ '^(ability|saving_throw|ability_check|passive|speed|sense|hp|spell|attack):[a-z_]+$';
