DROP TABLE IF EXISTS dnd.active_spell;
DROP TABLE IF EXISTS dnd.campaign_character_state;
DROP TABLE IF EXISTS dnd.campaign_change;
DROP TABLE IF EXISTS dnd.campaign_item;
ALTER TABLE dnd.character_item DROP CONSTRAINT IF EXISTS ck_character_item_charges_used;
ALTER TABLE dnd.character_item
    DROP COLUMN IF EXISTS holder_hidden,
    DROP COLUMN IF EXISTS quest,
    DROP COLUMN IF EXISTS pinned,
    DROP COLUMN IF EXISTS charges_used;
ALTER TABLE dnd.campaign DROP COLUMN IF EXISTS currency;
