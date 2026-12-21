-- name: CarriedItem :one
-- An item a character carries, with its text, for using it at the table.
SELECT ci.id, ci.character_id, COALESCE(ci.custom_name, it.name, '')::varchar AS name, ci.quantity, ci.charges_used,
       ci.recharge_pending, ci.pinned, it.category, it.subcategory,
       COALESCE(ci.custom_description, it.description, '')::varchar AS description
FROM dnd.character_item ci
LEFT JOIN dnd.item it ON it.id = ci.item_id
WHERE ci.id = @id::uuid AND ci.character_id = @character_id::uuid;

-- name: ItemSnapshot :one
-- The item's whole row, for its undo.
SELECT to_jsonb(ci.*)::jsonb AS item FROM dnd.character_item ci WHERE ci.id = @id::uuid;

-- name: SetItemUse :one
UPDATE dnd.character_item
SET quantity = @quantity::integer, charges_used = @charges_used::smallint, recharge_pending = @recharge_pending::boolean,
    updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid
RETURNING updated_at;

-- name: UseUpItem :exec
DELETE FROM dnd.character_item WHERE id = @id::uuid;

-- name: ItemsToRecharge :many
-- The campaign's characters' items with charges used or a recharge waiting, with their text.
SELECT ci.id, ci.character_id, COALESCE(ci.custom_name, it.name, '')::varchar AS name, ci.quantity, ci.charges_used,
       ci.recharge_pending, COALESCE(ci.custom_description, it.description, '')::varchar AS description
FROM dnd.character_item ci
JOIN dnd.campaign_character cc ON cc.character_id = ci.character_id AND cc.campaign_id = @campaign_id::uuid
LEFT JOIN dnd.item it ON it.id = ci.item_id
WHERE ci.charges_used > 0 OR ci.recharge_pending
ORDER BY ci.character_id, ci.created_at, ci.id;

-- name: AddItemUndo :one
INSERT INTO dnd_vtt.item_undo (campaign_id, items, created_by, updated_by)
VALUES (@campaign_id::uuid, @items::jsonb, @by::uuid, @by::uuid)
RETURNING id;

-- name: ExpireItemUndos :exec
DELETE FROM dnd_vtt.item_undo WHERE created_at < now() - interval '1 hour';

-- name: TakeItemUndo :one
-- The undo, gone once taken: it's used once.
DELETE FROM dnd_vtt.item_undo WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
RETURNING items, created_by;

-- name: RestoreItemUse :execrows
-- The item's quantity, charges and recharge as they were, unless it changed since (changed_at).
UPDATE dnd.character_item
SET quantity = (@item::jsonb ->> 'quantity')::integer, charges_used = (@item::jsonb ->> 'charges_used')::smallint,
    recharge_pending = (@item::jsonb ->> 'recharge_pending')::boolean, updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND updated_at = @changed_at::timestamptz;

-- name: ReinsertItem :execrows
-- A used-up item back, as it was, unless something has its id.
INSERT INTO dnd.character_item (id, character_id, item_id, custom_name, custom_description, quantity, equipped,
                                attuned, level_received, note, granted_by_id, given_by, given_campaign_id,
                                charges_used, pinned, quest, holder_hidden, recharge_pending, created_at, created_by,
                                updated_at, updated_by)
SELECT (j ->> 'id')::uuid, (j ->> 'character_id')::uuid, (j ->> 'item_id')::uuid, j ->> 'custom_name',
       j ->> 'custom_description', (j ->> 'quantity')::integer, (j ->> 'equipped')::boolean,
       (j ->> 'attuned')::boolean, (j ->> 'level_received')::integer, j ->> 'note', (j ->> 'granted_by_id')::uuid,
       (j ->> 'given_by')::uuid, (j ->> 'given_campaign_id')::uuid, (j ->> 'charges_used')::smallint,
       (j ->> 'pinned')::boolean, (j ->> 'quest')::boolean, (j ->> 'holder_hidden')::boolean,
       (j ->> 'recharge_pending')::boolean, (j ->> 'created_at')::timestamptz, (j ->> 'created_by')::uuid, now(),
       @by::uuid
FROM (SELECT @item::jsonb AS j) s
WHERE NOT EXISTS (SELECT 1 FROM dnd.character_item WHERE id = (s.j ->> 'id')::uuid)
  AND EXISTS (SELECT 1 FROM dnd."character" WHERE id = (s.j ->> 'character_id')::uuid);
