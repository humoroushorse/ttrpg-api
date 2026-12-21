-- Mirror of py_dnd's Alembic 2e9b6c4d8f17, for sqlc and Go test databases only: an item whose recharge waits for its
-- players' roll (docs/vtt/lld-dnd.md, "Items at the table").
ALTER TABLE dnd.character_item ADD COLUMN recharge_pending boolean DEFAULT false NOT NULL;
