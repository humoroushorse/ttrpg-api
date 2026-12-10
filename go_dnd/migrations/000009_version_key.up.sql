-- Mirror of py_dnd Alembic revision c4e9a1f2b7d6 (version key). Never applied to the shared
-- database: Alembic owns it. See README.md here.
--
-- version_key: rows with the same key are versions of one entry (the 2014 and 2024 Fireball). It
-- starts as the slug without hyphens; the ETL can set it to tie a renamed reprint to its original.

ALTER TABLE dnd.spell ADD COLUMN version_key character varying;
UPDATE dnd.spell SET version_key = replace(slug, '-', '');
ALTER TABLE dnd.spell ALTER COLUMN version_key SET NOT NULL;
CREATE INDEX ix_dnd_spell_version_key ON dnd.spell USING btree (version_key);

ALTER TABLE dnd.monster ADD COLUMN version_key character varying;
UPDATE dnd.monster SET version_key = replace(slug, '-', '');
ALTER TABLE dnd.monster ALTER COLUMN version_key SET NOT NULL;
CREATE INDEX ix_dnd_monster_version_key ON dnd.monster USING btree (version_key);

ALTER TABLE dnd.dnd_class ADD COLUMN version_key character varying;
UPDATE dnd.dnd_class SET version_key = replace(slug, '-', '');
ALTER TABLE dnd.dnd_class ALTER COLUMN version_key SET NOT NULL;
CREATE INDEX ix_dnd_dnd_class_version_key ON dnd.dnd_class USING btree (version_key);

ALTER TABLE dnd.subclass ADD COLUMN version_key character varying;
UPDATE dnd.subclass SET version_key = replace(slug, '-', '');
ALTER TABLE dnd.subclass ALTER COLUMN version_key SET NOT NULL;
CREATE INDEX ix_dnd_subclass_version_key ON dnd.subclass USING btree (version_key);

ALTER TABLE dnd.species ADD COLUMN version_key character varying;
UPDATE dnd.species SET version_key = replace(slug, '-', '');
ALTER TABLE dnd.species ALTER COLUMN version_key SET NOT NULL;
CREATE INDEX ix_dnd_species_version_key ON dnd.species USING btree (version_key);

ALTER TABLE dnd.background ADD COLUMN version_key character varying;
UPDATE dnd.background SET version_key = replace(slug, '-', '');
ALTER TABLE dnd.background ALTER COLUMN version_key SET NOT NULL;
CREATE INDEX ix_dnd_background_version_key ON dnd.background USING btree (version_key);

ALTER TABLE dnd.feat ADD COLUMN version_key character varying;
UPDATE dnd.feat SET version_key = replace(slug, '-', '');
ALTER TABLE dnd.feat ALTER COLUMN version_key SET NOT NULL;
CREATE INDEX ix_dnd_feat_version_key ON dnd.feat USING btree (version_key);

ALTER TABLE dnd.item ADD COLUMN version_key character varying;
UPDATE dnd.item SET version_key = replace(slug, '-', '');
ALTER TABLE dnd.item ALTER COLUMN version_key SET NOT NULL;
CREATE INDEX ix_dnd_item_version_key ON dnd.item USING btree (version_key);

ALTER TABLE dnd.condition ADD COLUMN version_key character varying;
UPDATE dnd.condition SET version_key = replace(slug, '-', '');
ALTER TABLE dnd.condition ALTER COLUMN version_key SET NOT NULL;
CREATE INDEX ix_dnd_condition_version_key ON dnd.condition USING btree (version_key);

ALTER TABLE dnd.glossary_entry ADD COLUMN version_key character varying;
UPDATE dnd.glossary_entry SET version_key = replace(slug, '-', '');
ALTER TABLE dnd.glossary_entry ALTER COLUMN version_key SET NOT NULL;
CREATE INDEX ix_dnd_glossary_entry_version_key ON dnd.glossary_entry USING btree (version_key);

CREATE OR REPLACE VIEW dnd.catalog_entry AS
SELECT 'class'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id, version_key FROM dnd.dnd_class
UNION ALL
SELECT 'subclass'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id, version_key FROM dnd.subclass
UNION ALL
SELECT 'species'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id, version_key FROM dnd.species
UNION ALL
SELECT 'background'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id, version_key FROM dnd.background
UNION ALL
SELECT 'feat'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id, version_key FROM dnd.feat
UNION ALL
SELECT 'spell'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id, version_key FROM dnd.spell
UNION ALL
SELECT 'item'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id, version_key FROM dnd.item;
