DROP VIEW dnd.catalog_entry;

CREATE VIEW dnd.catalog_entry AS
SELECT 'class'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id FROM dnd.dnd_class
UNION ALL
SELECT 'subclass'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id FROM dnd.subclass
UNION ALL
SELECT 'species'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id FROM dnd.species
UNION ALL
SELECT 'background'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id FROM dnd.background
UNION ALL
SELECT 'feat'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id FROM dnd.feat
UNION ALL
SELECT 'spell'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id FROM dnd.spell
UNION ALL
SELECT 'item'::text AS category, id, slug, name, dnd_version_year, is_unearthed_arcana, deleted_at, source_id FROM dnd.item;

DROP INDEX dnd.ix_dnd_spell_version_key;
ALTER TABLE dnd.spell DROP COLUMN version_key;

DROP INDEX dnd.ix_dnd_monster_version_key;
ALTER TABLE dnd.monster DROP COLUMN version_key;

DROP INDEX dnd.ix_dnd_dnd_class_version_key;
ALTER TABLE dnd.dnd_class DROP COLUMN version_key;

DROP INDEX dnd.ix_dnd_subclass_version_key;
ALTER TABLE dnd.subclass DROP COLUMN version_key;

DROP INDEX dnd.ix_dnd_species_version_key;
ALTER TABLE dnd.species DROP COLUMN version_key;

DROP INDEX dnd.ix_dnd_background_version_key;
ALTER TABLE dnd.background DROP COLUMN version_key;

DROP INDEX dnd.ix_dnd_feat_version_key;
ALTER TABLE dnd.feat DROP COLUMN version_key;

DROP INDEX dnd.ix_dnd_item_version_key;
ALTER TABLE dnd.item DROP COLUMN version_key;

DROP INDEX dnd.ix_dnd_condition_version_key;
ALTER TABLE dnd.condition DROP COLUMN version_key;

DROP INDEX dnd.ix_dnd_glossary_entry_version_key;
ALTER TABLE dnd.glossary_entry DROP COLUMN version_key;
