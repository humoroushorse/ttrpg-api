-- Mirror of py_dnd Alembic revision 9c2f4e7a1d35 (spell effects). Never applied to the shared database: Alembic
-- owns it. See README.md here.
--
-- effects: the ETL's effect atoms for a spell, as feats, conditions and items have (Bless: roll_bonus 1d4 on attack
-- and saving_throw).
ALTER TABLE dnd.spell ADD COLUMN effects jsonb NOT NULL DEFAULT '[]'::jsonb;
