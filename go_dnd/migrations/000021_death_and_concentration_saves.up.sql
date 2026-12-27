-- Mirror of py_dnd's Alembic revision f3b8d1c6a2e5 (death and concentration saves).
-- stable: three death save successes (it stays at 0 hit points and rolls no more; the counts are back to 0).
-- concentration_save_dc: damage while concentrating, the Constitution save waiting to be rolled (the higher of two).
ALTER TABLE dnd.character_state ADD COLUMN stable boolean DEFAULT false NOT NULL;
ALTER TABLE dnd.character_state ADD COLUMN concentration_save_dc smallint;
