-- Mirror of py_dnd Alembic revision 5a8d3e6f1c42 (spell area shapes). Never applied to the shared
-- database: Alembic owns it. See README.md here.
--
-- area_shapes: every shape of the spell's areas, as written. One CASE per shape, as a generated column can't
-- take a subquery or a set-returning function.
ALTER TABLE dnd.spell ADD COLUMN area_shapes text[] GENERATED ALWAYS AS (array_remove(ARRAY[
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "sphere")' THEN 'sphere' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "emanation")' THEN 'emanation' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "cube")' THEN 'cube' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "cone")' THEN 'cone' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "line")' THEN 'line' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "cylinder")' THEN 'cylinder' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "wall")' THEN 'wall' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "hemisphere")' THEN 'hemisphere' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "square")' THEN 'square' END,
    CASE WHEN vtt @? '$.modes[*].areas.options[*] ? (@.shape == "circle")' THEN 'circle' END
], NULL)) STORED;
