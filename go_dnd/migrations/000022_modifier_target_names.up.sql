-- Mirror of py_dnd's Alembic revision a9c4e7b2d5f8 (modifier target names).
-- A character modifier's target takes the atoms' names: a roll's where there is a roll (save.dex ->
-- saving_throw:dex, skill.stealth -> ability_check:stealth) and a number's otherwise, with a colon (ability.str ->
-- ability:str). ac, initiative and defense stay as they are.
UPDATE dnd.character_modifier SET target = CASE
    WHEN target = 'save.all' THEN 'saving_throw'
    WHEN target LIKE 'save.%' THEN 'saving_throw:' || substr(target, 6)
    WHEN target LIKE 'skill.%' THEN 'ability_check:' || substr(target, 7)
    ELSE replace(target, '.', ':')
END
WHERE target ~ '^(ability|save|skill|passive|speed|sense|hp|spell|attack)\.[a-z_]+$';
