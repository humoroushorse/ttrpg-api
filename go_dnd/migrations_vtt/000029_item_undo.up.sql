-- Undo for what the table did to items (docs/vtt/lld-dnd.md, "Items at the table"): a potion drunk, charges spent, a
-- recharge. Each row is one snackbar's Undo: the items as they were (their whole rows, so a used-up one comes back)
-- and when each was changed, so an undo after a later change is refused. Kept an hour.
CREATE TABLE dnd_vtt.item_undo (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    -- [{character_item_id, character_id, row, changed_at}]: row is the item before (to_jsonb), changed_at the
    -- updated_at after, null when it was used up and deleted
    items jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_item_undo PRIMARY KEY (id),
    CONSTRAINT ck_item_undo_items CHECK (jsonb_typeof(items) = 'array'),
    CONSTRAINT fk_item_undo_campaign FOREIGN KEY (campaign_id) REFERENCES dnd.campaign(id) ON DELETE CASCADE,
    CONSTRAINT fk_item_undo_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_item_undo_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
-- the old ones go as new ones come
CREATE INDEX ix_dnd_vtt_item_undo_created_at ON dnd_vtt.item_undo USING btree (created_at);
