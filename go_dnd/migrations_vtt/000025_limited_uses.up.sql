-- Limited uses and item charges (docs/vtt/lld-dnd.md, "The sheet's Actions tab and limited uses"): how many of each
-- limited use a character has used in its campaign, and how many charges an inventory item has used, wherever the
-- character is.
ALTER TABLE dnd_vtt.character_state
    -- used per limited use key (resource:rages, feature:<slug>, ...); missing: none used. Rests give them back
    ADD COLUMN uses_used jsonb DEFAULT '{}'::jsonb NOT NULL,
    ADD CONSTRAINT ck_character_state_uses CHECK (jsonb_typeof(uses_used) = 'object');

-- An inventory item's charges used. The row goes with the item; how many it has is read from the item's text.
CREATE TABLE dnd_vtt.item_charge (
    character_item_id uuid NOT NULL,
    used smallint DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_item_charge PRIMARY KEY (character_item_id),
    CONSTRAINT ck_item_charge_used CHECK (used BETWEEN 0 AND 100),
    CONSTRAINT fk_item_charge_character_item FOREIGN KEY (character_item_id) REFERENCES dnd.character_item(id) ON DELETE CASCADE,
    CONSTRAINT fk_item_charge_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_item_charge_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
