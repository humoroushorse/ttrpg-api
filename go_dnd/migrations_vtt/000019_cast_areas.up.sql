-- Cast areas (docs/vtt/lld-dnd.md, "Spells tab and cast areas"): a spell area cast from the Spells tab keeps its
-- spell, the token it was cast from and its shape, so it can be edited as a cast and can move with its caster.
ALTER TABLE dnd_vtt.scene_area
    -- the catalog's spell; spell_name stays when the spell leaves the catalog
    ADD COLUMN spell_id uuid,
    -- the token it was cast from; null: freeform, cast by nobody. No foreign key: a reset deletes the scene's tokens
    -- and puts them back under the same ids, which a foreign key's ON DELETE would have already cut. A token that's
    -- gone just means no caster, and its return (a reset, the trash) brings the link back
    ADD COLUMN caster_token_id uuid,
    -- the shape as cast: {kind, option, origin, toward, size_feet, width_feet}, in cells and feet. The cells stay
    -- what the map and the rules use; this is for editing the cast
    ADD COLUMN shape jsonb,
    -- moves with its caster's token (an emanation, Spirit Guardians)
    ADD COLUMN follows_caster boolean DEFAULT false NOT NULL,
    ADD CONSTRAINT ck_scene_area_shape CHECK (shape IS NULL OR jsonb_typeof(shape) = 'object'),
    ADD CONSTRAINT ck_scene_area_cast CHECK (kind = 'spell' OR (spell_id IS NULL AND caster_token_id IS NULL AND shape IS NULL)),
    ADD CONSTRAINT ck_scene_area_follows_caster CHECK (NOT follows_caster OR caster_token_id IS NOT NULL),
    ADD CONSTRAINT fk_scene_area_spell FOREIGN KEY (spell_id) REFERENCES dnd.spell(id) ON DELETE SET NULL;
-- a token's moves look up the areas following it
CREATE INDEX ix_dnd_vtt_scene_area_caster_token_id ON dnd_vtt.scene_area USING btree (caster_token_id)
    WHERE (follows_caster);
-- the spell's foreign key
CREATE INDEX ix_dnd_vtt_scene_area_spell_id ON dnd_vtt.scene_area USING btree (spell_id) WHERE (spell_id IS NOT NULL);
