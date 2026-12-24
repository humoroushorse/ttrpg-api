-- Mirror of py_dnd Alembic revision b5e1a9c3d7f2 (character always on). Never applied to the shared database:
-- Alembic owns it. See README.md here.
--
-- The at-will spells switched on for a character (Guidance, True Strike, Shillelagh): on every roll and attack they
-- fit until switched off. The character's own, in or out of a campaign.
CREATE TABLE dnd.character_always_on (
    character_id uuid NOT NULL,
    spell_id uuid NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_character_always_on PRIMARY KEY (character_id, spell_id),
    CONSTRAINT fk_character_always_on_character_id_character FOREIGN KEY (character_id) REFERENCES dnd."character"(id) ON DELETE CASCADE,
    CONSTRAINT fk_character_always_on_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_character_always_on_spell_id_spell FOREIGN KEY (spell_id) REFERENCES dnd.spell(id),
    CONSTRAINT fk_character_always_on_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
CREATE INDEX ix_dnd_character_always_on_updated_at ON dnd.character_always_on USING btree (updated_at);
