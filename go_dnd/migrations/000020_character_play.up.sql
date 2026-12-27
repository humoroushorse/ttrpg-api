-- Mirror of py_dnd's Alembic revision e2a7c5d9f1b4 (character play).
-- A character's own play settings, used when it has no campaign: {"dice": "app" | "players"}, the same shape as a
-- campaign's settings.play; empty means the defaults (the app rolls).
ALTER TABLE dnd."character" ADD COLUMN play jsonb DEFAULT '{}'::jsonb NOT NULL;
