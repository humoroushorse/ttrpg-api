-- The tabletop (schema dnd_vtt): scenes, tokens, who's on which scene, and the campaign's event log.
-- Every write starts with LockTableState inside its transaction, so a campaign's commands apply one at
-- a time and their events commit in seq order.

-- name: EnsureCampaignState :exec
-- The campaign's state row, made on the first write at its table.
INSERT INTO dnd_vtt.campaign_state (campaign_id, created_by, updated_by)
VALUES (@campaign_id::uuid, @user_id::uuid, @user_id::uuid)
ON CONFLICT (campaign_id) DO NOTHING;

-- name: LockTableState :one
-- The active scene, the last seq, the table's settings, the curtain, and the caller's own scene (null: they
-- follow the active one) and whether the curtain is lifted for them, with the campaign's state row locked until
-- the transaction ends.
SELECT s.active_scene_id, s.last_seq, s.settings, m.scene_id AS member_scene_id,
       s.curtain, s.curtain_seq, COALESCE(m.curtain_lifted, false)::boolean AS curtain_lifted
FROM dnd_vtt.campaign_state s
LEFT JOIN dnd_vtt.member_state m ON m.campaign_id = s.campaign_id AND m.user_id = @user_id::uuid
WHERE s.campaign_id = @campaign_id::uuid
FOR UPDATE OF s;

-- name: TableState :one
-- LockTableState without the lock, for reads. No row: nobody has set up this campaign's table yet.
SELECT s.active_scene_id, s.last_seq, s.settings, m.scene_id AS member_scene_id,
       s.curtain, s.curtain_seq, COALESCE(m.curtain_lifted, false)::boolean AS curtain_lifted
FROM dnd_vtt.campaign_state s
LEFT JOIN dnd_vtt.member_state m ON m.campaign_id = s.campaign_id AND m.user_id = @user_id::uuid
WHERE s.campaign_id = @campaign_id::uuid;

-- name: SetTableSettings :exec
-- The route merges and validates them first.
UPDATE dnd_vtt.campaign_state
SET settings = @settings::jsonb, updated_at = now(), updated_by = @by::uuid
WHERE campaign_id = @campaign_id::uuid;

-- name: SetCurtain :exec
-- seq: the curtain.changed event's
UPDATE dnd_vtt.campaign_state
SET curtain = @curtain::boolean, curtain_seq = @seq::bigint, updated_at = now(), updated_by = @by::uuid
WHERE campaign_id = @campaign_id::uuid;

-- name: ClearCurtainLifted :exec
-- The curtain comes down again for everyone lifted but these.
UPDATE dnd_vtt.member_state
SET curtain_lifted = false, updated_at = now(), updated_by = @by::uuid
WHERE campaign_id = @campaign_id::uuid AND curtain_lifted AND NOT (user_id = ANY(@keep_user_ids::uuid[]));

-- name: LiftCurtainFor :exec
-- The route checks each is a player of the campaign first.
INSERT INTO dnd_vtt.member_state (campaign_id, user_id, curtain_lifted, created_by, updated_by)
SELECT @campaign_id::uuid, lifted, true, @by::uuid, @by::uuid FROM unnest(@user_ids::uuid[]) AS lifted
ON CONFLICT (campaign_id, user_id)
DO UPDATE SET curtain_lifted = true, updated_at = now(), updated_by = EXCLUDED.updated_by
WHERE NOT dnd_vtt.member_state.curtain_lifted;

-- name: CurtainLifted :many
-- The players the curtain is lifted for (DMs' state).
SELECT user_id FROM dnd_vtt.member_state
WHERE campaign_id = @campaign_id::uuid AND curtain_lifted
ORDER BY user_id;

-- name: CountSummons :one
-- Markers on a scene that a character controls: the cap on a player's summons.
SELECT count(*)::int AS summons FROM dnd_vtt.scene_token
WHERE scene_id = @scene_id::uuid AND campaign_id = @campaign_id::uuid
  AND controller_character_id = @character_id::uuid AND kind = 'marker';

-- name: SetActiveScene :exec
UPDATE dnd_vtt.campaign_state
SET active_scene_id = sqlc.narg(scene_id)::uuid, updated_at = now(), updated_by = @user_id::uuid
WHERE campaign_id = @campaign_id::uuid;

-- name: AppendEvent :one
-- Takes the next seq and writes the event in one statement. LockTableState must come first in the
-- transaction, so no other command can take a seq between the two.
WITH next AS (
    UPDATE dnd_vtt.campaign_state
    SET last_seq = last_seq + 1, updated_at = now(), updated_by = @user_id::uuid
    WHERE campaign_id = @campaign_id::uuid
    RETURNING last_seq
)
INSERT INTO dnd_vtt.event (campaign_id, seq, scene_id, type, audience, payload, command_id, created_by)
SELECT @campaign_id::uuid, next.last_seq, sqlc.narg(scene_id)::uuid, @type::varchar, @audience::varchar,
       @payload::jsonb, sqlc.narg(command_id)::uuid, @user_id::uuid
FROM next
RETURNING seq, created_at;

-- name: CommandSeq :one
-- The first event a command made, when the same command_id was already applied (a retried request).
SELECT seq FROM dnd_vtt.event
WHERE campaign_id = @campaign_id::uuid AND command_id = @command_id::uuid
ORDER BY seq
LIMIT 1;

-- name: EventsAfter :many
-- Replay, oldest first. The stream filters each event by audience and scene for its viewer.
SELECT seq, scene_id, type, audience, payload, created_at, created_by
FROM dnd_vtt.event
WHERE campaign_id = @campaign_id::uuid AND seq > @after_seq::bigint
ORDER BY seq
LIMIT sqlc.arg(max_events)::int;

-- name: OldestSeq :one
-- The first seq still in the log (history past its retention is dropped). A tab asking to replay from
-- before it reloads the scene instead. 0 when the campaign has no events.
SELECT COALESCE(min(seq), 0)::bigint AS seq FROM dnd_vtt.event WHERE campaign_id = @campaign_id::uuid;

-- name: CreateEventPartitions :many
-- This month's and the next months' partitions of the log; returns the ones it made.
SELECT dnd_vtt.create_event_partitions(@months_ahead::int)::text AS partition;

-- name: DropEventPartitions :many
-- Drops the months past the log's retention; returns their names.
SELECT dnd_vtt.drop_event_partitions(make_interval(days => @keep_days::int))::text AS partition;

-- name: TryJobLock :one
-- Whether this transaction got the job's lock (released when it ends): every pod runs the daily jobs,
-- and one does the work.
SELECT pg_try_advisory_xact_lock(@key::bigint) AS locked;

-- name: SetLockTimeout :exec
-- For this transaction only. Creating or dropping a partition locks the whole log briefly; waiting
-- behind a long transaction would stall every write queued behind it.
SELECT set_config('lock_timeout', @timeout::text, true);

-- name: DefaultPartitionHasRows :one
-- Rows land in event_default only when the partition job fell behind.
SELECT EXISTS (SELECT 1 FROM dnd_vtt.event_default) AS has_rows;

-- name: MemberScenes :many
-- The players the DM moved off the active scene, and where to.
SELECT user_id, scene_id::uuid AS scene_id
FROM dnd_vtt.member_state
WHERE campaign_id = @campaign_id::uuid AND scene_id IS NOT NULL;

-- name: SetMemberScene :exec
-- Moves one member to a scene; a null scene sends them back to the active one.
INSERT INTO dnd_vtt.member_state (campaign_id, user_id, scene_id, created_by, updated_by)
VALUES (@campaign_id::uuid, @user_id::uuid, sqlc.narg(scene_id)::uuid, @by::uuid, @by::uuid)
ON CONFLICT (campaign_id, user_id)
DO UPDATE SET scene_id = EXCLUDED.scene_id, updated_at = now(), updated_by = EXCLUDED.updated_by;

-- name: ClearMemberScenes :many
-- Everyone follows the active scene again; returns who had been moved off it.
UPDATE dnd_vtt.member_state
SET scene_id = NULL, updated_at = now(), updated_by = @by::uuid
WHERE campaign_id = @campaign_id::uuid AND scene_id IS NOT NULL
RETURNING user_id;

-- name: CreateScene :one
-- A scene, last among its siblings.
INSERT INTO dnd_vtt.scene (campaign_id, parent_id, sort_order, name, background_sources, grid_type,
                           width_cells, height_cells, cell_px, grid_offset_x, grid_offset_y, grid_distance,
                           grid_units, settings, created_by, updated_by)
VALUES (@campaign_id::uuid, sqlc.narg(parent_id)::uuid,
        (SELECT COALESCE(max(sort_order) + 1, 0)::int FROM dnd_vtt.scene
         WHERE campaign_id = @campaign_id::uuid AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid
           AND deleted_at IS NULL),
        @name::varchar, @background_sources::jsonb, @grid_type::varchar, @width_cells::int, @height_cells::int,
        @cell_px::float8, @grid_offset_x::float8, @grid_offset_y::float8, @grid_distance::float8,
        @grid_units::varchar, @settings::jsonb, @by::uuid, @by::uuid)
RETURNING *;

-- name: Scene :one
-- A live scene by id alone (the /vtt/scenes/{id} routes); the caller then checks its campaign.
SELECT * FROM dnd_vtt.scene WHERE id = @id::uuid AND deleted_at IS NULL;

-- name: Scenes :many
-- A campaign's live scenes; the client builds the tree from parent_id and sort_order.
SELECT * FROM dnd_vtt.scene
WHERE campaign_id = @campaign_id::uuid AND deleted_at IS NULL
ORDER BY sort_order, name, id;

-- name: UpdateScene :one
-- Every editable column. The route merges a PATCH into the current row first, so a null parent_id
-- means "top level", not "unchanged".
UPDATE dnd_vtt.scene
SET parent_id = sqlc.narg(parent_id)::uuid, sort_order = @sort_order::int, name = @name::varchar,
    background_sources = @background_sources::jsonb, grid_type = @grid_type::varchar,
    width_cells = @width_cells::int, height_cells = @height_cells::int, cell_px = @cell_px::float8,
    grid_offset_x = @grid_offset_x::float8, grid_offset_y = @grid_offset_y::float8,
    grid_distance = @grid_distance::float8, grid_units = @grid_units::varchar, settings = @settings::jsonb,
    updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid AND deleted_at IS NULL
RETURNING *;

-- name: SceneSubtree :many
-- A live scene and every live scene under it: what a delete trashes, and where a move may not go.
-- UNION, not UNION ALL, so a cycle (the API never makes one) still ends.
WITH RECURSIVE tree AS (
    SELECT s.id FROM dnd_vtt.scene s
    WHERE s.campaign_id = @campaign_id::uuid AND s.id = @id::uuid AND s.deleted_at IS NULL
    UNION
    SELECT c.id FROM dnd_vtt.scene c JOIN tree ON c.parent_id = tree.id
    WHERE c.campaign_id = @campaign_id::uuid AND c.deleted_at IS NULL
)
SELECT id FROM tree;

-- name: TrashScenes :exec
-- One deleted_at for all of them (now() is the transaction's start), so they're restored together.
UPDATE dnd_vtt.scene
SET deleted_at = now(), deleted_by = @by::uuid, updated_at = now(), updated_by = @by::uuid
WHERE campaign_id = @campaign_id::uuid AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- name: TrashedScenes :many
-- A campaign's scenes in the trash, newest first: the DM's "Recently deleted". A subtree trashed
-- together shares one deleted_at.
SELECT * FROM dnd_vtt.scene
WHERE campaign_id = @campaign_id::uuid AND deleted_at IS NOT NULL
ORDER BY deleted_at DESC, sort_order, name, id;

-- name: TrashedScene :one
-- A scene in the trash by id alone (the restore route); the caller then checks its campaign.
SELECT * FROM dnd_vtt.scene WHERE id = @id::uuid AND deleted_at IS NOT NULL;

-- name: TrashedTogether :many
-- A trashed scene and the scenes under it that were trashed with it (the same deleted_at): what a
-- restore brings back. One trashed earlier on its own stays in the trash.
WITH RECURSIVE tree AS (
    SELECT s.id, s.deleted_at FROM dnd_vtt.scene s
    WHERE s.campaign_id = @campaign_id::uuid AND s.id = @id::uuid AND s.deleted_at IS NOT NULL
    UNION
    SELECT c.id, c.deleted_at FROM dnd_vtt.scene c JOIN tree ON c.parent_id = tree.id
    WHERE c.campaign_id = @campaign_id::uuid AND c.deleted_at = tree.deleted_at
)
SELECT id FROM tree;

-- name: RestoreScenes :exec
UPDATE dnd_vtt.scene
SET deleted_at = NULL, deleted_by = NULL, updated_at = now(), updated_by = @by::uuid
WHERE campaign_id = @campaign_id::uuid AND id = ANY(@ids::uuid[]) AND deleted_at IS NOT NULL;

-- name: MoveSceneToTop :one
-- A restored scene whose parent is still in the trash goes to the top level, last.
UPDATE dnd_vtt.scene
SET parent_id = NULL,
    sort_order = (SELECT COALESCE(max(sort_order) + 1, 0)::int FROM dnd_vtt.scene
                  WHERE campaign_id = @campaign_id::uuid AND parent_id IS NULL AND deleted_at IS NULL),
    updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
RETURNING *;

-- name: PurgeTrashedScenes :execrows
-- Hard-deletes up to max_scenes scenes that have been in the trash longer than keep_days, oldest first.
-- The foreign keys take the scenes under them, their tokens and start layouts; players moved to one go
-- back to the active scene. The event log keeps its rows.
DELETE FROM dnd_vtt.scene
WHERE id IN (SELECT s.id FROM dnd_vtt.scene s
             WHERE s.deleted_at < now() - make_interval(days => @keep_days::int)
             ORDER BY s.deleted_at
             LIMIT sqlc.arg(max_scenes)::int);

-- name: NextTokenNumber :one
-- The scene's next "#n": past every number handed out before (a removed #3 isn't reused) and past any
-- the DM set by hand.
UPDATE dnd_vtt.scene s
SET last_token_number = GREATEST(
        s.last_token_number,
        COALESCE((SELECT max(t.number) FROM dnd_vtt.scene_token t WHERE t.scene_id = s.id), 0)) + 1
WHERE s.id = @scene_id::uuid AND s.campaign_id = @campaign_id::uuid
RETURNING s.last_token_number;

-- name: SceneTokens :many
-- A scene's tokens, with what a character token takes from the sheet when it doesn't set its own
-- name or image, and its character's hit points and conditions. Tokens of soft-deleted characters are
-- left out.
SELECT t.id, t.campaign_id, t.scene_id, t.kind, t.character_id, t.controller_character_id, t.name,
       t.player_name, t.number, t.disposition, t.player_disposition, t.image_url, t.x, t.y, t.size_cells,
       t.layer, t.monster_id, t.seen_by, t.created_at, t.created_by, t.updated_at, t.updated_by,
       t.hp_current AS token_hp_current, t.hp_max AS token_hp_max, t.hp_temp AS token_hp_temp,
       t.armor_class AS token_armor_class, t.effects AS token_effects,
       c.name AS character_name, COALESCE(c.details ->> 'portrait', '')::varchar AS character_portrait,
       cs.hp_current, cs.hp_max, cs.hp_temp, cs.armor_class, cs.effects, cs.exhaustion, cs.death_successes,
       cs.death_failures, cs.stable, ca.spell_name AS concentrating_on, cs.concentration_save_dc, cs.slots_used, cs.pact_slots_used,
       cs.uses_used,
       dnd_vtt.character_players_at(t.campaign_id, COALESCE(t.character_id, t.controller_character_id))::uuid[] AS players_at
FROM dnd_vtt.scene_token t
LEFT JOIN dnd."character" c ON c.id = t.character_id
LEFT JOIN dnd.character_state cs ON cs.character_id = t.character_id
LEFT JOIN dnd.active_spell ca ON ca.character_id = t.character_id AND ca.concentration
WHERE t.scene_id = @scene_id::uuid AND (t.character_id IS NULL OR c.deleted_at IS NULL)
ORDER BY t.created_at, t.id;

-- name: CombatantTokensElsewhere :many
-- The tokens of a fight's combatants that went to another scene through a link (the fight spans both), as
-- SceneTokens has them: a fight reads its combatants' tokens wherever they are.
SELECT t.id, t.campaign_id, t.scene_id, t.kind, t.character_id, t.controller_character_id, t.name,
       t.player_name, t.number, t.disposition, t.player_disposition, t.image_url, t.x, t.y, t.size_cells,
       t.layer, t.monster_id, t.seen_by, t.created_at, t.created_by, t.updated_at, t.updated_by,
       t.hp_current AS token_hp_current, t.hp_max AS token_hp_max, t.hp_temp AS token_hp_temp,
       t.armor_class AS token_armor_class, t.effects AS token_effects,
       c.name AS character_name, COALESCE(c.details ->> 'portrait', '')::varchar AS character_portrait,
       cs.hp_current, cs.hp_max, cs.hp_temp, cs.armor_class, cs.effects, cs.exhaustion, cs.death_successes,
       cs.death_failures, cs.stable, ca.spell_name AS concentrating_on, cs.concentration_save_dc, cs.slots_used, cs.pact_slots_used,
       cs.uses_used,
       dnd_vtt.character_players_at(t.campaign_id, COALESCE(t.character_id, t.controller_character_id))::uuid[] AS players_at
FROM dnd_vtt.combatant cb
JOIN dnd_vtt.scene_token t ON t.id = cb.token_id
LEFT JOIN dnd."character" c ON c.id = t.character_id
LEFT JOIN dnd.character_state cs ON cs.character_id = t.character_id
LEFT JOIN dnd.active_spell ca ON ca.character_id = t.character_id AND ca.concentration
WHERE cb.encounter_id = @encounter_id::uuid AND t.scene_id <> @scene_id::uuid
  AND (t.character_id IS NULL OR c.deleted_at IS NULL)
ORDER BY t.created_at, t.id;

-- name: MoveTokenToScene :exec
-- Through a scene link to another scene: the same token (its id, play state and fight), there.
UPDATE dnd_vtt.scene_token
SET scene_id = @scene_id::uuid, x = @x::float8, y = @y::float8, number = sqlc.narg(number)::int,
    updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: StartTokensElsewhere :many
-- A start layout's tokens that are on another scene now (through a link): a reset takes them back.
SELECT t.* FROM dnd_vtt.scene_start_token st
JOIN dnd_vtt.scene_token t ON t.id = st.token_id
WHERE st.scene_id = @scene_id::uuid AND st.campaign_id = @campaign_id::uuid AND t.scene_id <> st.scene_id
ORDER BY t.id;

-- name: CharacterPlayersOn :many
-- The players of a character (its owner, its editors) who are on this scene: the active one, or where a DM moved
-- them. They follow it through a link.
SELECT m.user_id
FROM dnd."character" c
JOIN dnd.campaign g ON g.id = @campaign_id::uuid
JOIN dnd.campaign_member m ON m.campaign_id = g.id AND m.role = 'player' AND m.user_id <> g.owner_id
     AND (m.user_id = c.owner_id
          OR EXISTS (SELECT 1 FROM dnd.character_editor e WHERE e.character_id = c.id AND e.user_id = m.user_id))
LEFT JOIN dnd_vtt.member_state ms ON ms.campaign_id = g.id AND ms.user_id = m.user_id
LEFT JOIN dnd_vtt.campaign_state cs ON cs.campaign_id = g.id
WHERE c.id = @character_id::uuid AND COALESCE(ms.scene_id, cs.active_scene_id) = @scene_id::uuid
ORDER BY m.user_id;

-- name: PlayedTokens :many
-- The campaign's tokens a character plays (its own, or a summon it controls), with the scenes its players are on:
-- what away is worked out from, before and after players move.
SELECT t.id, t.scene_id, t.layer, t.seen_by, t.character_id, t.controller_character_id,
       dnd_vtt.character_players_at(t.campaign_id, COALESCE(t.character_id, t.controller_character_id))::uuid[] AS players_at
FROM dnd_vtt.scene_token t
JOIN dnd_vtt.scene s ON s.id = t.scene_id AND s.deleted_at IS NULL
WHERE t.campaign_id = @campaign_id::uuid AND COALESCE(t.character_id, t.controller_character_id) IS NOT NULL
ORDER BY t.scene_id, t.id;

-- name: Token :one
-- A token of the campaign on a live scene.
SELECT t.* FROM dnd_vtt.scene_token t
JOIN dnd_vtt.scene s ON s.id = t.scene_id AND s.deleted_at IS NULL
WHERE t.id = @id::uuid AND t.campaign_id = @campaign_id::uuid;

-- name: AddToken :one
INSERT INTO dnd_vtt.scene_token (campaign_id, scene_id, kind, character_id, controller_character_id, name,
                                 player_name, number, disposition, player_disposition, image_url, x, y,
                                 size_cells, layer, monster_id, hp_current, hp_max, armor_class, seen_by,
                                 created_by, updated_by)
VALUES (@campaign_id::uuid, @scene_id::uuid, @kind::varchar, sqlc.narg(character_id)::uuid,
        sqlc.narg(controller_character_id)::uuid, sqlc.narg(name)::varchar, sqlc.narg(player_name)::varchar,
        sqlc.narg(number)::int, @disposition::varchar, sqlc.narg(player_disposition)::varchar,
        sqlc.narg(image_url)::varchar, @x::float8, @y::float8, @size_cells::float8, @layer::varchar,
        sqlc.narg(monster_id)::uuid, sqlc.narg(hp_current)::int, sqlc.narg(hp_max)::int,
        sqlc.narg(armor_class)::int, COALESCE(sqlc.narg(seen_by)::varchar, 'everyone'), @by::uuid, @by::uuid)
RETURNING *;

-- name: MoveToken :exec
UPDATE dnd_vtt.scene_token
SET x = @x::float8, y = @y::float8, updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: UpdateToken :one
-- Every editable column but the position. The route merges the command into the current row first, so
-- a null name on a character token means "the sheet's", not "unchanged".
UPDATE dnd_vtt.scene_token
SET controller_character_id = sqlc.narg(controller_character_id)::uuid, name = sqlc.narg(name)::varchar,
    player_name = sqlc.narg(player_name)::varchar, number = sqlc.narg(number)::int,
    disposition = @disposition::varchar, player_disposition = sqlc.narg(player_disposition)::varchar,
    image_url = sqlc.narg(image_url)::varchar, size_cells = @size_cells::float8, layer = @layer::varchar,
    seen_by = @seen_by::varchar, updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
RETURNING *;

-- name: RemoveToken :exec
DELETE FROM dnd_vtt.scene_token WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: SceneToken :one
-- One token as SceneTokens returns it, for a command's answer and its event.
SELECT t.id, t.campaign_id, t.scene_id, t.kind, t.character_id, t.controller_character_id, t.name,
       t.player_name, t.number, t.disposition, t.player_disposition, t.image_url, t.x, t.y, t.size_cells,
       t.layer, t.monster_id, t.seen_by, t.created_at, t.created_by, t.updated_at, t.updated_by,
       t.hp_current AS token_hp_current, t.hp_max AS token_hp_max, t.hp_temp AS token_hp_temp,
       t.armor_class AS token_armor_class, t.effects AS token_effects,
       c.name AS character_name, COALESCE(c.details ->> 'portrait', '')::varchar AS character_portrait,
       cs.hp_current, cs.hp_max, cs.hp_temp, cs.armor_class, cs.effects, cs.exhaustion, cs.death_successes,
       cs.death_failures, cs.stable, ca.spell_name AS concentrating_on, cs.concentration_save_dc, cs.slots_used, cs.pact_slots_used,
       cs.uses_used,
       dnd_vtt.character_players_at(t.campaign_id, COALESCE(t.character_id, t.controller_character_id))::uuid[] AS players_at
FROM dnd_vtt.scene_token t
LEFT JOIN dnd."character" c ON c.id = t.character_id
LEFT JOIN dnd.character_state cs ON cs.character_id = t.character_id
LEFT JOIN dnd.active_spell ca ON ca.character_id = t.character_id AND ca.concentration
WHERE t.id = @id::uuid AND t.campaign_id = @campaign_id::uuid;

-- name: ClearSceneStart :exec
-- Saving a start layout replaces the one before.
DELETE FROM dnd_vtt.scene_start_token WHERE scene_id = @scene_id::uuid AND campaign_id = @campaign_id::uuid;

-- name: SaveSceneStart :execrows
-- The scene's tokens as they are now become its start layout (ClearSceneStart first). Tokens of
-- soft-deleted characters are off the table, so they stay out of it too.
INSERT INTO dnd_vtt.scene_start_token (campaign_id, scene_id, token_id, kind, character_id,
                                       controller_character_id, name, player_name, number, disposition,
                                       player_disposition, image_url, x, y, size_cells, layer, hp_current,
                                       hp_max, hp_temp, armor_class, effects, monster_id, seen_by, created_by,
                                       updated_by)
SELECT t.campaign_id, t.scene_id, t.id, t.kind, t.character_id, t.controller_character_id, t.name,
       t.player_name, t.number, t.disposition, t.player_disposition, t.image_url, t.x, t.y, t.size_cells,
       t.layer, t.hp_current, t.hp_max, t.hp_temp, t.armor_class, t.effects, t.monster_id, t.seen_by, @by::uuid,
       @by::uuid
FROM dnd_vtt.scene_token t
LEFT JOIN dnd."character" c ON c.id = t.character_id
WHERE t.scene_id = @scene_id::uuid AND t.campaign_id = @campaign_id::uuid
  AND (t.character_id IS NULL OR c.deleted_at IS NULL);

-- name: MarkSceneStartSaved :one
UPDATE dnd_vtt.scene
SET start_saved_at = now(), start_saved_by = @by::uuid, updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid AND deleted_at IS NULL
RETURNING *;

-- name: ClearSceneTokens :exec
-- A reset's first half: the scene's tokens go. Those of soft-deleted characters stay, hidden as they
-- were, so restoring the character still brings them back.
DELETE FROM dnd_vtt.scene_token t
WHERE t.scene_id = @scene_id::uuid AND t.campaign_id = @campaign_id::uuid
  AND NOT EXISTS (SELECT 1 FROM dnd."character" c WHERE c.id = t.character_id AND c.deleted_at IS NOT NULL);

-- name: RestoreSceneStart :exec
-- A reset's second half: the start layout's tokens, under their own ids, moved onto the scene if it
-- shrank since (a refitted grid). Ordered by id, so they keep the order they were first placed in.
INSERT INTO dnd_vtt.scene_token (id, campaign_id, scene_id, kind, character_id, controller_character_id,
                                 name, player_name, number, disposition, player_disposition, image_url, x,
                                 y, size_cells, layer, hp_current, hp_max, hp_temp, armor_class, effects,
                                 monster_id, seen_by, created_by, updated_by)
SELECT st.token_id, st.campaign_id, st.scene_id, st.kind, st.character_id, st.controller_character_id,
       st.name, st.player_name, st.number, st.disposition, st.player_disposition, st.image_url,
       LEAST(GREATEST(st.x, 0), GREATEST(s.width_cells - st.size_cells, 0))::float8,
       LEAST(GREATEST(st.y, 0), GREATEST(s.height_cells - st.size_cells, 0))::float8,
       st.size_cells, st.layer, st.hp_current, st.hp_max, st.hp_temp, st.armor_class, st.effects,
       st.monster_id, st.seen_by, @by::uuid, @by::uuid
FROM dnd_vtt.scene_start_token st
JOIN dnd_vtt.scene s ON s.id = st.scene_id
LEFT JOIN dnd."character" c ON c.id = st.character_id
WHERE st.scene_id = @scene_id::uuid AND st.campaign_id = @campaign_id::uuid
  AND (st.character_id IS NULL OR c.deleted_at IS NULL)
ORDER BY st.token_id;
-- Copying a scene (internal/tabletop/copy.go): one scene at a time, parents first.
-- name: CopyScene :one
-- A live scene's map, grid and settings as a new scene; no start layout yet. A null sort_order puts it last among
-- its new siblings.
INSERT INTO dnd_vtt.scene (campaign_id, parent_id, sort_order, name, background_sources, grid_type, width_cells,
                           height_cells, cell_px, grid_offset_x, grid_offset_y, grid_distance, grid_units, settings,
                           created_by, updated_by)
SELECT @campaign_id::uuid, sqlc.narg(parent_id)::uuid,
       COALESCE(sqlc.narg(sort_order)::int,
                (SELECT COALESCE(max(o.sort_order) + 1, 0)::int FROM dnd_vtt.scene o
                 WHERE o.campaign_id = @campaign_id::uuid AND o.parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid
                   AND o.deleted_at IS NULL)),
       @name::varchar, s.background_sources, s.grid_type, s.width_cells, s.height_cells, s.cell_px, s.grid_offset_x,
       s.grid_offset_y, s.grid_distance, s.grid_units, s.settings, @by::uuid, @by::uuid
FROM dnd_vtt.scene s
WHERE s.id = @source_id::uuid AND s.deleted_at IS NULL
RETURNING *;
-- name: CopySceneMarkers :many
-- A scene's markers, from its start layout or as they are now, onto the copy under new ids: hit points full, no
-- temporary ones, no effects. keep_controllers is false across campaigns (the controller is this campaign's).
-- Spots past the edge (a start saved before the scene shrank) come onto it, as a reset puts them. Each original's
-- id with its copy's, for the spell areas cast from them. The new ids are made after the sort, so in its order.
WITH src AS MATERIALIZED (
SELECT uuidv7()::uuid AS new_id, m.id, m.controller_character_id, m.name, m.player_name, m.number, m.disposition,
       m.player_disposition, m.image_url, m.x, m.y, m.size_cells, m.layer, m.hp_max, m.armor_class, m.monster_id,
       m.seen_by
FROM (SELECT st.token_id AS id, st.controller_character_id, st.name, st.player_name, st.number, st.disposition,
             st.player_disposition, st.image_url, st.x, st.y, st.size_cells, st.layer, st.hp_max, st.armor_class,
             st.monster_id, st.seen_by
      FROM dnd_vtt.scene_start_token st
      WHERE @from_start::bool AND st.scene_id = @source_id::uuid AND st.kind = 'marker'
      UNION ALL
      SELECT t.id, t.controller_character_id, t.name, t.player_name, t.number, t.disposition, t.player_disposition,
             t.image_url, t.x, t.y, t.size_cells, t.layer, t.hp_max, t.armor_class, t.monster_id, t.seen_by
      FROM dnd_vtt.scene_token t
      WHERE NOT @from_start::bool AND t.scene_id = @source_id::uuid AND t.kind = 'marker') m
ORDER BY m.id
), copied AS (
INSERT INTO dnd_vtt.scene_token (id, campaign_id, scene_id, kind, controller_character_id, name, player_name, number,
                                 disposition, player_disposition, image_url, x, y, size_cells, layer, hp_current,
                                 hp_max, hp_temp, armor_class, effects, monster_id, seen_by, created_by, updated_by)
SELECT src.new_id, @campaign_id::uuid, @scene_id::uuid, 'marker',
       CASE WHEN @keep_controllers::bool THEN src.controller_character_id END,
       src.name, src.player_name, src.number, src.disposition, src.player_disposition, src.image_url,
       LEAST(GREATEST(src.x, 0), GREATEST(s.width_cells - src.size_cells, 0))::float8,
       LEAST(GREATEST(src.y, 0), GREATEST(s.height_cells - src.size_cells, 0))::float8,
       src.size_cells, src.layer, src.hp_max, src.hp_max, 0, src.armor_class, '[]'::jsonb, src.monster_id, src.seen_by,
       @by::uuid, @by::uuid
FROM src
JOIN dnd_vtt.scene s ON s.id = @scene_id::uuid
ORDER BY src.new_id
RETURNING id
)
SELECT src.id AS source_token_id, src.new_id AS token_id FROM src;
-- name: CopySceneAreas :execrows
-- A scene's areas onto the copy, in the order they were made: the others, spell areas, or both. A spell area keeps
-- the token it was cast from when that token was copied too (source_token_ids[i] became token_ids[i]).
INSERT INTO dnd_vtt.scene_area (campaign_id, scene_id, kind, name, description, active, shown, difficult, cells,
                                cell_count, caster_character_id, spell_name, spell_id, caster_token_id, shape,
                                follows_caster, created_by, updated_by)
SELECT @campaign_id::uuid, @scene_id::uuid, a.kind, a.name, a.description, a.active, a.shown, a.difficult, a.cells,
       a.cell_count, a.caster_character_id, a.spell_name, a.spell_id,
       (@token_ids::uuid[])[array_position(@source_token_ids::uuid[], a.caster_token_id)], a.shape,
       a.follows_caster AND array_position(@source_token_ids::uuid[], a.caster_token_id) IS NOT NULL,
       @by::uuid, @by::uuid
FROM dnd_vtt.scene_area a
WHERE a.scene_id = @source_id::uuid
  AND CASE WHEN a.kind = 'spell' THEN @spell_areas::bool ELSE @areas::bool END
ORDER BY a.created_at, a.id;
-- name: SetLastTokenNumber :exec
-- A copy's counter starts past the numbers it was given, as the original's is past its own.
UPDATE dnd_vtt.scene s
SET last_token_number = COALESCE((SELECT max(t.number) FROM dnd_vtt.scene_token t WHERE t.scene_id = s.id), 0)
WHERE s.id = @scene_id::uuid AND s.campaign_id = @campaign_id::uuid;

-- name: CharacterState :one
-- A character's play state, in a campaign or not. No row: never changed (full hit points, no effects). What it
-- concentrates on is its concentration's active spell.
SELECT cs.hp_current, cs.hp_max, cs.hp_temp, cs.armor_class, cs.effects, cs.exhaustion, cs.death_successes,
       cs.death_failures, cs.stable, ca.spell_name AS concentrating_on, cs.concentration_save_dc, cs.slots_used,
       cs.pact_slots_used, cs.uses_used
FROM dnd.character_state cs
LEFT JOIN dnd.active_spell ca ON ca.character_id = cs.character_id AND ca.concentration
WHERE cs.character_id = @character_id::uuid;

-- name: SaveCharacterState :exec
INSERT INTO dnd.character_state (character_id, hp_current, hp_max, hp_temp, armor_class, effects, exhaustion,
                                 death_successes, death_failures, stable, concentration_save_dc,
                                 slots_used, pact_slots_used, uses_used, created_by, updated_by)
VALUES (@character_id::uuid, sqlc.narg(hp_current)::int, sqlc.narg(hp_max)::int,
        @hp_temp::int, sqlc.narg(armor_class)::int, @effects::jsonb, @exhaustion::smallint,
        @death_successes::smallint, @death_failures::smallint, @stable::boolean,
        sqlc.narg(concentration_save_dc)::smallint, @slots_used::smallint[], @pact_slots_used::smallint,
        @uses_used::jsonb, @by::uuid, @by::uuid)
ON CONFLICT (character_id) DO UPDATE
SET hp_current = EXCLUDED.hp_current, hp_max = EXCLUDED.hp_max, hp_temp = EXCLUDED.hp_temp,
    armor_class = EXCLUDED.armor_class, effects = EXCLUDED.effects, exhaustion = EXCLUDED.exhaustion,
    death_successes = EXCLUDED.death_successes, death_failures = EXCLUDED.death_failures, stable = EXCLUDED.stable,
    concentration_save_dc = EXCLUDED.concentration_save_dc,
    slots_used = EXCLUDED.slots_used,
    pact_slots_used = EXCLUDED.pact_slots_used, uses_used = EXCLUDED.uses_used, updated_at = now(),
    updated_by = EXCLUDED.updated_by;

-- name: SetTokenPlay :exec
-- A marker's hit points, armor class and effects (a character's are on character_state).
UPDATE dnd_vtt.scene_token
SET hp_current = sqlc.narg(hp_current)::int, hp_max = sqlc.narg(hp_max)::int, hp_temp = @hp_temp::int,
    armor_class = sqlc.narg(armor_class)::int, effects = @effects::jsonb, updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: CharactersWithEffect :many
-- Through the GIN index: what a caster's concentration holds up
-- ([{"source_character_id": ..., "concentration": true}]), or what a turn ends
-- ([{"deadline": {"encounter_id": ..., "combatant_id": ..., "at": "start"}}]).
SELECT cs.character_id FROM dnd.character_state cs
JOIN dnd.campaign_character cc ON cc.character_id = cs.character_id
WHERE cc.campaign_id = @campaign_id::uuid AND cs.effects <> '[]'::jsonb AND cs.effects @> @pattern::jsonb;

-- name: TokensWithEffect :many
-- The same for markers. effects <> '[]' matches the partial index's predicate.
SELECT id FROM dnd_vtt.scene_token
WHERE campaign_id = @campaign_id::uuid AND effects <> '[]'::jsonb AND effects @> @pattern::jsonb;

-- name: LastPlayChange :one
-- The newest change to a character's or a marker's play state in the last 15 minutes, to undo it: its
-- payload has the state before it. Recent rows only, so it reads this month's partition, newest first.
SELECT seq, type, payload FROM dnd_vtt.event
WHERE campaign_id = @campaign_id::uuid AND created_at > now() - interval '15 minutes'
  AND type = ANY(@types::varchar[]) AND payload -> 'previous' IS NOT NULL
  AND (payload ->> 'character_id' = @target::text OR payload -> 'token' ->> 'id' = @target::text)
ORDER BY seq DESC
LIMIT 1;

-- name: OwnerCharacterIDs :many
-- The campaign's characters a user owns: what leaves the campaign with them.
SELECT cc.character_id
FROM dnd.campaign_character cc
JOIN dnd."character" c ON c.id = cc.character_id
WHERE cc.campaign_id = @campaign_id::uuid AND c.owner_id = @user_id::uuid;

-- name: TokensOfCharacters :many
-- Every token in the campaign that is one of these characters (removed when they leave) or that one of
-- them controls (it loses its controller).
SELECT id, scene_id, layer, seen_by, character_id, controller_character_id,
       (character_id IS NOT NULL AND character_id = ANY(@ids::uuid[]))::bool AS is_character
FROM dnd_vtt.scene_token
WHERE campaign_id = @campaign_id::uuid
  AND (character_id = ANY(@ids::uuid[]) OR controller_character_id = ANY(@ids::uuid[]));

-- name: CampaignSeqs :many
-- The last seq of each of these campaigns: a pod's check that it hasn't missed an event.
SELECT campaign_id, last_seq FROM dnd_vtt.campaign_state WHERE campaign_id = ANY(@ids::uuid[]);

-- name: CampaignCharacterEditors :many
-- The campaign's live characters, each with its owner and whether the caller is on its editor list:
-- what access.Character needs to answer EditBuild, for every token at once.
SELECT cc.character_id, c.owner_id,
       EXISTS (SELECT 1 FROM dnd.character_editor e WHERE e.character_id = c.id AND e.user_id = @user_id::uuid) AS editor
FROM dnd.campaign_character cc
JOIN dnd."character" c ON c.id = cc.character_id AND c.deleted_at IS NULL
WHERE cc.campaign_id = @campaign_id::uuid;

-- Encounters (internal/tabletop/encounters.go). RecordKnownCombatants from a stream connecting runs
-- outside the table lock; it only adds rows.

-- name: PlayerFights :many
-- The fights these characters are in (a token of theirs, or a summon they control): a player's fights on other
-- scenes follow them.
SELECT e.id AS encounter_id, e.scene_id, c.id AS combatant_id
FROM dnd_vtt.encounter e
JOIN dnd_vtt.combatant c ON c.encounter_id = e.id
JOIN dnd_vtt.scene_token t ON t.id = c.token_id
WHERE e.campaign_id = @campaign_id::uuid
  AND COALESCE(t.character_id, t.controller_character_id) = ANY(@character_ids::uuid[])
ORDER BY e.id, c.id;

-- name: WaitingCombatant :one
-- The combatant a character's token is in the campaign's running fights with, its initiative not rolled yet (the
-- sheet's initiative roll goes to it). No row: no fight waits for it.
SELECT c.id AS combatant_id, e.scene_id
FROM dnd_vtt.combatant c
JOIN dnd_vtt.encounter e ON e.id = c.encounter_id
JOIN dnd_vtt.scene_token t ON t.id = c.token_id
WHERE t.campaign_id = @campaign_id::uuid AND t.character_id = @character_id::uuid AND e.campaign_id = @campaign_id::uuid
  AND c.initiative IS NULL
ORDER BY e.created_at, c.id
LIMIT 1;

-- name: SceneEncounter :one
-- No row: none is running there.
SELECT * FROM dnd_vtt.encounter WHERE scene_id = @scene_id::uuid AND campaign_id = @campaign_id::uuid;

-- name: SceneEncounters :many
-- What trashing a subtree ends first.
SELECT * FROM dnd_vtt.encounter WHERE campaign_id = @campaign_id::uuid AND scene_id = ANY(@scene_ids::uuid[]);

-- name: CreateEncounter :one
INSERT INTO dnd_vtt.encounter (campaign_id, scene_id, created_by, updated_by)
VALUES (@campaign_id::uuid, @scene_id::uuid, @by::uuid, @by::uuid)
RETURNING *;

-- name: SetEncounterTurn :one
-- Unindexed columns, so a turn is a HOT update.
UPDATE dnd_vtt.encounter
SET round = @round::int, turn_combatant_id = sqlc.narg(turn_combatant_id)::uuid, turn_sort = sqlc.narg(turn_sort)::int,
    turn_seq = sqlc.narg(turn_seq)::bigint, updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
RETURNING *;

-- name: DeleteEncounter :exec
-- Its combatants and who knew them go with it (foreign keys).
DELETE FROM dnd_vtt.encounter WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: Combatants :many
-- known: whether user_id has seen it. DMs pass the nil uuid.
SELECT c.*,
       EXISTS (SELECT 1 FROM dnd_vtt.combatant_known k WHERE k.combatant_id = c.id AND k.user_id = @user_id::uuid) AS known
FROM dnd_vtt.combatant c
WHERE c.encounter_id = @encounter_id::uuid
ORDER BY c.sort, c.id;

-- name: TokenCombatant :one
-- No row: the token isn't in a fight.
SELECT * FROM dnd_vtt.combatant WHERE token_id = @token_id::uuid;

-- name: TokenCombatants :many
-- What a character leaving the campaign takes out of fights.
SELECT c.id, c.token_id, c.encounter_id, e.scene_id
FROM dnd_vtt.combatant c
JOIN dnd_vtt.encounter e ON e.id = c.encounter_id
WHERE c.token_id = ANY(@token_ids::uuid[]);

-- name: AddCombatant :one
INSERT INTO dnd_vtt.combatant (encounter_id, token_id, initiative, initiative_bonus, roll, sort, created_by, updated_by)
VALUES (@encounter_id::uuid, @token_id::uuid, sqlc.narg(initiative)::int, @initiative_bonus::int, sqlc.narg(roll)::int,
        @sort::int, @by::uuid, @by::uuid)
RETURNING *;

-- name: UpdateCombatant :one
-- The command merges into the current row first, so a null initiative means "not rolled".
UPDATE dnd_vtt.combatant
SET initiative = sqlc.narg(initiative)::int, initiative_bonus = @initiative_bonus::int, roll = sqlc.narg(roll)::int,
    reaction_used = @reaction_used::bool, hidden_snapshot = sqlc.narg(hidden_snapshot)::jsonb,
    moved_away = @moved_away::bool, action_used = @action_used::bool, bonus_action_used = @bonus_action_used::bool,
    movement_used = @movement_used::int, movement_extra = @movement_extra::int, speed = sqlc.narg(speed)::int,
    updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND encounter_id = @encounter_id::uuid
RETURNING *;

-- name: SetCombatantSorts :exec
-- Only the rows whose place changed are written.
UPDATE dnd_vtt.combatant c
SET sort = v.sort, updated_at = now(), updated_by = @by::uuid
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@sorts::int[]) AS sort) v
WHERE c.id = v.id AND c.encounter_id = @encounter_id::uuid AND c.sort <> v.sort;

-- name: RemoveCombatant :exec
-- If it was its turn, the turn goes null and turn_sort keeps the place.
DELETE FROM dnd_vtt.combatant WHERE id = @id::uuid AND encounter_id = @encounter_id::uuid;

-- name: RecordKnownCombatants :exec
-- Every player on the scene now has seen its fight's visible combatants; user_id and combatant_id
-- narrow it. A player is on the scene the DM moved them to, or the active one.
INSERT INTO dnd_vtt.combatant_known (combatant_id, campaign_id, user_id, created_by, updated_by)
SELECT c.id, e.campaign_id, m.user_id, @by::uuid, @by::uuid
FROM dnd_vtt.encounter e
JOIN dnd_vtt.campaign_state s ON s.campaign_id = e.campaign_id
JOIN dnd.campaign_member m ON m.campaign_id = e.campaign_id AND m.role = 'player'
LEFT JOIN dnd_vtt.member_state ms ON ms.campaign_id = m.campaign_id AND ms.user_id = m.user_id
JOIN dnd_vtt.combatant c ON c.encounter_id = e.id
JOIN dnd_vtt.scene_token t ON t.id = c.token_id AND t.layer = 'tokens' AND t.seen_by = 'everyone'
LEFT JOIN dnd."character" ch ON ch.id = t.character_id
WHERE e.scene_id = @scene_id::uuid AND e.campaign_id = @campaign_id::uuid
  AND COALESCE(ms.scene_id, s.active_scene_id) = e.scene_id
  AND (t.character_id IS NULL OR ch.deleted_at IS NULL)
  AND (sqlc.narg(user_id)::uuid IS NULL OR m.user_id = sqlc.narg(user_id)::uuid)
  AND (sqlc.narg(combatant_id)::uuid IS NULL OR c.id = sqlc.narg(combatant_id)::uuid)
ON CONFLICT (combatant_id, user_id) DO NOTHING;

-- name: KnownCombatants :many
SELECT k.combatant_id
FROM dnd_vtt.encounter e
JOIN dnd_vtt.combatant c ON c.encounter_id = e.id
JOIN dnd_vtt.combatant_known k ON k.combatant_id = c.id AND k.user_id = @user_id::uuid
WHERE e.scene_id = @scene_id::uuid AND e.campaign_id = @campaign_id::uuid;

-- name: EventAt :one
-- The encounter.turned that turn.previous undoes, by the primary key's index.
SELECT seq, type, payload FROM dnd_vtt.event WHERE campaign_id = @campaign_id::uuid AND seq = @seq::bigint;

-- Areas (internal/tabletop/areas.go). cells are runs per row, [[y, x_from, x_to]], checked by the API.

-- name: SceneAreas :many
SELECT * FROM dnd_vtt.scene_area
WHERE scene_id = @scene_id::uuid AND campaign_id = @campaign_id::uuid
ORDER BY created_at, id;

-- name: SceneArea :one
SELECT * FROM dnd_vtt.scene_area WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: AddArea :one
INSERT INTO dnd_vtt.scene_area (campaign_id, scene_id, kind, name, description, active, shown, difficult, cells,
                                cell_count, caster_character_id, spell_name, spell_id, caster_token_id, shape,
                                follows_caster, active_spell_id, ends_with_turn, created_by, updated_by)
VALUES (@campaign_id::uuid, @scene_id::uuid, @kind::varchar, @name::varchar, sqlc.narg(description)::varchar,
        @active::bool, @shown::bool, @difficult::bool, @cells::jsonb, @cell_count::int,
        sqlc.narg(caster_character_id)::uuid, sqlc.narg(spell_name)::varchar, sqlc.narg(spell_id)::uuid,
        sqlc.narg(caster_token_id)::uuid, sqlc.narg(shape)::jsonb, @follows_caster::bool,
        sqlc.narg(active_spell_id)::uuid, @ends_with_turn::bool, @by::uuid, @by::uuid)
RETURNING *;

-- name: UpdateArea :one
-- The command merges into the current row first, so a null description means "the kind's".
UPDATE dnd_vtt.scene_area
SET name = @name::varchar, description = sqlc.narg(description)::varchar, active = @active::bool,
    shown = @shown::bool, difficult = @difficult::bool, cells = @cells::jsonb, cell_count = @cell_count::int,
    spell_name = sqlc.narg(spell_name)::varchar, caster_character_id = sqlc.narg(caster_character_id)::uuid,
    caster_token_id = sqlc.narg(caster_token_id)::uuid, shape = sqlc.narg(shape)::jsonb,
    follows_caster = @follows_caster::bool, updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
RETURNING *;

-- name: FollowingAreas :many
-- The areas that move with this token (an emanation).
SELECT * FROM dnd_vtt.scene_area
WHERE caster_token_id = @token_id::uuid AND follows_caster AND campaign_id = @campaign_id::uuid
ORDER BY created_at, id;
-- name: MoveArea :one
-- An area following its caster: its cells and the shape's origin, moved with the token.
UPDATE dnd_vtt.scene_area
SET cells = @cells::jsonb, cell_count = @cell_count::int, shape = sqlc.narg(shape)::jsonb, updated_at = now(),
    updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
RETURNING *;
-- Active spells (internal/tabletop/active_spells.go): a character's casts still going, and the areas each put down.
-- name: CatalogSpellForCast :one
-- A live catalog spell's name, level, duration and whether it needs concentration, for a cast.
SELECT name, level, duration_kind, is_concentration FROM dnd.spell WHERE id = @id::uuid AND deleted_at IS NULL;

-- name: CatalogSpellVtt :one
-- What the table reads from a catalog spell's rules: how many it targets, at each slot level.
SELECT vtt FROM dnd.spell WHERE id = @id::uuid AND deleted_at IS NULL;

-- An active spell is the game's (dnd.active_spell) and the table's part of it (dnd_vtt.active_spell_table: where
-- its area goes, its clock in a fight); the table reads both through dnd_vtt.active_spell_view.
-- name: AddActiveSpell :one
-- Both rows in one statement (the table's row is checked against the spell's at its end); its id, to read back.
WITH spell AS (
    INSERT INTO dnd.active_spell (campaign_id, character_id, spell_id, spell_name, level, slot, concentration,
                                  duration, created_by, updated_by)
    VALUES (@campaign_id::uuid, @character_id::uuid, sqlc.narg(spell_id)::uuid, @spell_name::varchar,
            @level::smallint, @slot::varchar, @concentration::bool, sqlc.narg(duration)::jsonb, @by::uuid, @by::uuid)
    RETURNING id, campaign_id
), on_table AS (
    INSERT INTO dnd_vtt.active_spell_table (active_spell_id, campaign_id, placement, cast_scene_id, cast_round,
                                            cast_combatant_id, created_by, updated_by)
    SELECT id, campaign_id, @placement::varchar, sqlc.narg(cast_scene_id)::uuid, sqlc.narg(cast_round)::int,
           sqlc.narg(cast_combatant_id)::uuid, @by::uuid, @by::uuid
    FROM spell
)
SELECT id FROM spell;
-- name: LockCharacterPlay :exec
-- A character with no campaign has no table lock: its own, until the transaction ends, so two changes from its sheet
-- don't overwrite each other.
SELECT pg_advisory_xact_lock(hashtextextended('character_play:' || CAST(@character_id::uuid AS text), 0));

-- name: AddSoloActiveSpell :one
-- A spell a character with no campaign cast from its sheet: no table part (no map, no fight).
INSERT INTO dnd.active_spell (campaign_id, character_id, spell_id, spell_name, level, slot, concentration, duration,
                              created_by, updated_by)
VALUES (NULL, @character_id::uuid, sqlc.narg(spell_id)::uuid, @spell_name::varchar, @level::smallint,
        @slot::varchar, @concentration::bool, sqlc.narg(duration)::jsonb, @by::uuid, @by::uuid)
RETURNING *;

-- name: SoloActiveSpells :many
-- A character's spells going with no campaign, oldest first.
SELECT * FROM dnd.active_spell WHERE character_id = @character_id::uuid AND campaign_id IS NULL ORDER BY created_at, id;

-- name: RemoveSoloActiveSpells :exec
DELETE FROM dnd.active_spell WHERE id = ANY(@ids::uuid[]) AND character_id = @character_id::uuid AND campaign_id IS NULL;

-- name: DetachLeavingSpells :exec
-- Characters leaving the campaign keep their active spells (the campaign they were cast in forgotten); the spells'
-- part on the table goes, and their areas stay on the map, no longer the spell's.
WITH spell AS (
    SELECT id FROM dnd.active_spell WHERE campaign_id = @campaign_id::uuid AND character_id = ANY(@ids::uuid[])
), areas AS (
    UPDATE dnd_vtt.scene_area SET active_spell_id = NULL, updated_at = now(), updated_by = @by::uuid
    WHERE campaign_id = @campaign_id::uuid AND active_spell_id IN (SELECT id FROM spell)
    RETURNING id
), on_table AS (
    DELETE FROM dnd_vtt.active_spell_table
    WHERE campaign_id = @campaign_id::uuid AND active_spell_id IN (SELECT id FROM spell)
    RETURNING active_spell_id
)
UPDATE dnd.active_spell SET campaign_id = NULL, updated_at = now(), updated_by = @by::uuid
WHERE id IN (SELECT id FROM spell);

-- name: ActiveSpell :one
SELECT * FROM dnd_vtt.active_spell_view WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;
-- name: ActiveSpells :many
-- The campaign's active spells, oldest first: every character's, or (character_ids) only those.
SELECT * FROM dnd_vtt.active_spell_view
WHERE campaign_id = @campaign_id::uuid
  AND (sqlc.narg(character_ids)::uuid[] IS NULL OR character_id = ANY(sqlc.narg(character_ids)::uuid[]))
ORDER BY created_at, id;
-- name: CharacterConcentrationSpells :many
-- A caster's active spells held up by its concentration: one (uq_dnd_active_spell_concentration).
SELECT * FROM dnd_vtt.active_spell_view
WHERE campaign_id = @campaign_id::uuid AND character_id = @character_id::uuid AND concentration
ORDER BY created_at, id;
-- name: RemoveStrayConcentration :exec
-- A caster's concentration the campaign's table doesn't see (cast with no campaign, or with no part on the table):
-- it goes before the caster concentrates here.
DELETE FROM dnd.active_spell s
WHERE s.character_id = @character_id::uuid AND s.concentration
  AND NOT EXISTS (SELECT 1 FROM dnd_vtt.active_spell_table t
                  WHERE t.active_spell_id = s.id AND t.campaign_id = @campaign_id::uuid);
-- name: RestoreActiveSpell :exec
-- An active spell a turn ended, back with its id as turn.previous puts it (its areas don't come back).
WITH spell AS (
    INSERT INTO dnd.active_spell (id, campaign_id, character_id, spell_id, spell_name, level, slot, concentration,
                                  duration, rounds_left, created_by, updated_by)
    VALUES (@id::uuid, @campaign_id::uuid, @character_id::uuid, sqlc.narg(spell_id)::uuid, @spell_name::varchar,
            @level::smallint, @slot::varchar, @concentration::bool, sqlc.narg(duration)::jsonb,
            sqlc.narg(rounds_left)::int, @by::uuid, @by::uuid)
    RETURNING id, campaign_id
)
INSERT INTO dnd_vtt.active_spell_table (active_spell_id, campaign_id, placement, cast_scene_id, cast_round,
                                        cast_combatant_id, deadline, created_by, updated_by)
SELECT id, campaign_id, @placement::varchar, sqlc.narg(cast_scene_id)::uuid, sqlc.narg(cast_round)::int,
       sqlc.narg(cast_combatant_id)::uuid, sqlc.narg(deadline)::jsonb, @by::uuid, @by::uuid
FROM spell;
-- name: ActiveSpellExists :one
SELECT EXISTS (SELECT 1 FROM dnd.active_spell WHERE id = @id::uuid);
-- name: SoloConcentrationSpell :many
-- A character's concentration with no campaign: one at most.
SELECT * FROM dnd.active_spell WHERE character_id = @character_id::uuid AND campaign_id IS NULL AND concentration;
-- name: PlaceActiveSpell :execrows
UPDATE dnd_vtt.active_spell_table SET placement = 'placed', updated_at = now(), updated_by = @by::uuid
WHERE active_spell_id = @id::uuid AND campaign_id = @campaign_id::uuid;
-- name: RemoveActiveSpell :exec
-- its row on the table goes with it
DELETE FROM dnd.active_spell WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: ActiveSpellAreas :many
-- The areas a cast put on the map, on whatever scene, for ending them with it.
SELECT * FROM dnd_vtt.scene_area
WHERE active_spell_id = ANY(@ids::uuid[]) AND campaign_id = @campaign_id::uuid
ORDER BY created_at, id;

-- name: CatalogSpellName :one
-- A live catalog spell's name, for a cast area naming only the spell.
SELECT name FROM dnd.spell WHERE id = @id::uuid AND deleted_at IS NULL;
-- name: RemoveArea :exec
DELETE FROM dnd_vtt.scene_area WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: ArrivalArea :one
-- The scene's arrival zone when it's on; no row: none.
SELECT * FROM dnd_vtt.scene_area
WHERE scene_id = @scene_id::uuid AND campaign_id = @campaign_id::uuid AND kind = 'arrival' AND active;

-- Scene links (internal/tabletop/links.go): a link and its two ends (side 0 where it was made, side 1 the far one).
-- name: SceneLinkEnds :many
-- The ends of the links touching any of these scenes, both ends of each, while neither end's scene is in the trash:
-- a scene's state, and what trashing or restoring scenes hides or brings back.
SELECT e.* FROM dnd_vtt.scene_link_end e
WHERE e.campaign_id = @campaign_id::uuid
  AND e.link_id IN (SELECT n.link_id FROM dnd_vtt.scene_link_end n
                    WHERE n.campaign_id = @campaign_id::uuid AND n.scene_id = ANY(@scene_ids::uuid[]))
  AND NOT EXISTS (SELECT 1 FROM dnd_vtt.scene_link_end o JOIN dnd_vtt.scene s ON s.id = o.scene_id
                  WHERE o.link_id = e.link_id AND s.deleted_at IS NOT NULL)
ORDER BY e.link_id, e.side;
-- name: SceneLinksByID :many
SELECT * FROM dnd_vtt.scene_link WHERE campaign_id = @campaign_id::uuid AND id = ANY(@ids::uuid[]);
-- name: AddSceneLink :one
INSERT INTO dnd_vtt.scene_link (campaign_id, players, through_on_arrival, created_by, updated_by)
VALUES (@campaign_id::uuid, @players::varchar, @through_on_arrival::boolean, @by::uuid, @by::uuid)
RETURNING *;
-- name: AddSceneLinkEnd :one
INSERT INTO dnd_vtt.scene_link_end (link_id, side, campaign_id, scene_id, x, y, description)
VALUES (@link_id::uuid, @side::smallint, @campaign_id::uuid, @scene_id::uuid, sqlc.narg(x)::int, sqlc.narg(y)::int,
        @description::varchar)
RETURNING *;
-- name: UpdateSceneLink :one
UPDATE dnd_vtt.scene_link
SET players = @players::varchar, through_on_arrival = @through_on_arrival::boolean, updated_at = now(),
    updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
RETURNING *;
-- name: UpdateSceneLinkEnd :one
-- The command merges into the current row first: an unfinished far end keeps null x and y.
UPDATE dnd_vtt.scene_link_end
SET x = sqlc.narg(x)::int, y = sqlc.narg(y)::int, description = @description::varchar
WHERE link_id = @link_id::uuid AND side = @side::smallint AND campaign_id = @campaign_id::uuid
RETURNING *;
-- name: RemoveSceneLink :exec
DELETE FROM dnd_vtt.scene_link WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;
-- name: LinkEndsOffScene :many
-- The descriptions of the ends that a scene of width × height would leave off it: a resize refuses them.
SELECT e.description FROM dnd_vtt.scene_link_end e
WHERE e.scene_id = @scene_id::uuid AND e.campaign_id = @campaign_id::uuid
  AND (e.x >= @width::int OR e.y >= @height::int)
ORDER BY e.description;
-- name: DeleteBrokenLinks :execrows
-- Links left with one end after the trash purge took a scene (and those under it) with the other.
DELETE FROM dnd_vtt.scene_link l
WHERE (SELECT count(*) FROM dnd_vtt.scene_link_end e WHERE e.link_id = l.id) < 2;
-- name: CopySceneLinks :execrows
-- The links with both ends inside the scenes copied, onto the copies (source_scene_ids[i] became scene_ids[i]),
-- in the order they were made. Their new ids are made after the sort, so in that order too.
WITH src AS MATERIALIZED (
SELECT uuidv7()::uuid AS new_id, l.id, l.players, l.through_on_arrival
FROM (SELECT k.id, k.players, k.through_on_arrival FROM dnd_vtt.scene_link k
      WHERE k.campaign_id = @source_campaign_id::uuid
        AND EXISTS (SELECT 1 FROM dnd_vtt.scene_link_end a WHERE a.link_id = k.id)
        AND NOT EXISTS (SELECT 1 FROM dnd_vtt.scene_link_end a
                        WHERE a.link_id = k.id AND NOT (a.scene_id = ANY(@source_scene_ids::uuid[])))
      ORDER BY k.created_at, k.id) l
), links AS (
INSERT INTO dnd_vtt.scene_link (id, campaign_id, players, through_on_arrival, created_by, updated_by)
SELECT src.new_id, @campaign_id::uuid, src.players, src.through_on_arrival, @by::uuid, @by::uuid FROM src
ORDER BY src.new_id
RETURNING id
)
INSERT INTO dnd_vtt.scene_link_end (link_id, side, campaign_id, scene_id, x, y, description)
SELECT src.new_id, e.side, @campaign_id::uuid,
       (@scene_ids::uuid[])[array_position(@source_scene_ids::uuid[], e.scene_id)], e.x, e.y, e.description
FROM src
JOIN dnd_vtt.scene_link_end e ON e.link_id = src.id;
-- name: SceneMeasures :many
-- A scene's shared measures, with who drew them and who they're shown to.
SELECT m.user_id, m.measure, m.audience, u.username
FROM dnd_vtt.scene_measure m
JOIN dnd."user" u ON u.id = m.user_id
WHERE m.campaign_id = @campaign_id::uuid AND m.scene_id = @scene_id::uuid
ORDER BY m.updated_at, m.user_id;

-- name: UserName :one
SELECT username FROM dnd."user" WHERE id = @id::uuid;

-- name: MeasureScene :many
-- Where the user's measure is: none, or its scene.
SELECT scene_id FROM dnd_vtt.scene_measure WHERE campaign_id = @campaign_id::uuid AND user_id = @user_id::uuid;

-- name: ShowMeasure :exec
-- The user's one measure, here, replacing the one they had anywhere.
INSERT INTO dnd_vtt.scene_measure (campaign_id, user_id, scene_id, measure, audience, created_by, updated_by)
VALUES (@campaign_id::uuid, @user_id::uuid, @scene_id::uuid, @measure::jsonb, @audience::text, @by::uuid, @by::uuid)
ON CONFLICT (campaign_id, user_id) DO UPDATE
SET scene_id = EXCLUDED.scene_id, measure = EXCLUDED.measure, audience = EXCLUDED.audience, updated_at = now(),
    updated_by = EXCLUDED.updated_by;

-- name: ClearMeasure :many
-- A user's measure, wherever it is: none, or the scene it was on.
DELETE FROM dnd_vtt.scene_measure
WHERE campaign_id = @campaign_id::uuid AND user_id = @user_id::uuid
RETURNING scene_id;

-- name: ClearMeasuresOffScene :many
-- Everyone's measures not on the scene kept (null: all of them), as the table moves on.
DELETE FROM dnd_vtt.scene_measure
WHERE campaign_id = @campaign_id::uuid
  AND (sqlc.narg(keep_scene_id)::uuid IS NULL OR scene_id <> sqlc.narg(keep_scene_id)::uuid)
RETURNING user_id, scene_id;

-- name: ClearMemberMeasureOffScene :many
-- A member's measure unless it's on the scene they're going to (null: wherever it is).
DELETE FROM dnd_vtt.scene_measure
WHERE campaign_id = @campaign_id::uuid AND user_id = @user_id::uuid
  AND (sqlc.narg(keep_scene_id)::uuid IS NULL OR scene_id <> sqlc.narg(keep_scene_id)::uuid)
RETURNING user_id, scene_id;

-- name: ClearScenesMeasures :many
-- The measures on scenes being trashed.
DELETE FROM dnd_vtt.scene_measure
WHERE campaign_id = @campaign_id::uuid AND scene_id = ANY(@ids::uuid[])
RETURNING user_id, scene_id;

-- name: SavedMarkers :many
SELECT * FROM dnd_vtt.saved_marker WHERE campaign_id = @campaign_id::uuid ORDER BY sort_order, created_at, id;

-- name: SavedMarker :one
SELECT * FROM dnd_vtt.saved_marker WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: SavedMarkerCampaign :one
-- Whose it is, for the routes that name only the saved marker.
SELECT campaign_id FROM dnd_vtt.saved_marker WHERE id = @id::uuid;

-- name: AddSavedMarker :one
-- Last in the list.
INSERT INTO dnd_vtt.saved_marker (campaign_id, name, player_name, disposition, player_disposition, image_url, size_cells,
                                  layer, seen_by, monster_id, hp_max, armor_class, sort_order, created_by, updated_by)
VALUES (@campaign_id::uuid, @name::varchar, sqlc.narg(player_name)::varchar, @disposition::varchar,
        sqlc.narg(player_disposition)::varchar, sqlc.narg(image_url)::varchar, @size_cells::float8, @layer::varchar,
        @seen_by::varchar, sqlc.narg(monster_id)::uuid, sqlc.narg(hp_max)::int, sqlc.narg(armor_class)::int,
        (SELECT COALESCE(MAX(sort_order) + 1, 0) FROM dnd_vtt.saved_marker WHERE campaign_id = @campaign_id::uuid),
        @by::uuid, @by::uuid)
RETURNING *;

-- name: UpdateSavedMarker :one
-- The route merges the request into the current row first.
UPDATE dnd_vtt.saved_marker
SET name = @name::varchar, player_name = sqlc.narg(player_name)::varchar, disposition = @disposition::varchar,
    player_disposition = sqlc.narg(player_disposition)::varchar, image_url = sqlc.narg(image_url)::varchar,
    size_cells = @size_cells::float8, layer = @layer::varchar, seen_by = @seen_by::varchar,
    monster_id = sqlc.narg(monster_id)::uuid, hp_max = sqlc.narg(hp_max)::int, armor_class = sqlc.narg(armor_class)::int,
    sort_order = @sort_order::int, updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
RETURNING *;

-- name: RemoveSavedMarker :exec
DELETE FROM dnd_vtt.saved_marker WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: MonsterExists :one
-- A catalog monster a saved marker may link to, for its stat block.
SELECT EXISTS (SELECT 1 FROM dnd.monster WHERE id = @id::uuid AND deleted_at IS NULL);

-- name: TurnAreas :many
-- A scene's shapes of spells with no duration, which go when the fight's turn moves on.
SELECT * FROM dnd_vtt.scene_area
WHERE scene_id = @scene_id::uuid AND campaign_id = @campaign_id::uuid AND ends_with_turn
ORDER BY created_at, id;

-- name: MonsterSpeed :one
-- A catalog monster's walking speed in feet; null when its stat block has none.
SELECT (stat_block ->> 'speed_walk')::int AS speed FROM dnd.monster WHERE id = @id::uuid;

-- name: AddTokenMove :exec
INSERT INTO dnd_vtt.token_move (campaign_id, scene_id, token_id, batch_id, from_x, from_y, to_x, to_y, feet,
                                combatant_id, turn_seq, created_by, updated_by)
VALUES (@campaign_id::uuid, @scene_id::uuid, @token_id::uuid, @batch_id::uuid, @from_x::float8, @from_y::float8,
        @to_x::float8, @to_y::float8, @feet::int, sqlc.narg(combatant_id)::uuid, sqlc.narg(turn_seq)::bigint, @by::uuid,
        @by::uuid);

-- name: LastOwnMoves :many
-- The caller's latest batch of moves not undone since @since, its tokens in the order they were moved.
SELECT * FROM dnd_vtt.token_move
WHERE batch_id = (SELECT m.batch_id FROM dnd_vtt.token_move m
                  WHERE m.campaign_id = @campaign_id::uuid AND m.created_by = @user_id::uuid AND NOT m.undone
                    AND m.created_at >= @since::timestamptz
                    AND (sqlc.narg(turn_seq)::bigint IS NULL OR m.turn_seq = sqlc.narg(turn_seq)::bigint)
                  ORDER BY m.created_at DESC, m.id DESC LIMIT 1)
ORDER BY created_at, id;

-- name: TokenLastMove :one
-- A token's latest move not undone, by anyone.
SELECT * FROM dnd_vtt.token_move
WHERE token_id = @token_id::uuid AND NOT undone
ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: UndoMoves :exec
UPDATE dnd_vtt.token_move SET undone = true, updated_at = now(), updated_by = @by::uuid
WHERE batch_id = @batch_id::uuid AND campaign_id = @campaign_id::uuid;

-- name: PurgeTokenMoves :execrows
-- Moves are kept a day: Undo reaches back a turn, or 15 minutes outside a fight.
DELETE FROM dnd_vtt.token_move WHERE created_at < now() - interval '1 day';

-- name: CharacterActions :many
-- A character's starred and recently used actions and spells.
SELECT * FROM dnd_vtt.character_action
WHERE campaign_id = @campaign_id::uuid AND character_id = @character_id::uuid
ORDER BY used_at DESC NULLS LAST, action_key;

-- name: SetActionFavorite :exec
INSERT INTO dnd_vtt.character_action (campaign_id, character_id, action_key, favorite, created_by, updated_by)
VALUES (@campaign_id::uuid, @character_id::uuid, @action_key::varchar, @favorite::bool, @by::uuid, @by::uuid)
ON CONFLICT (campaign_id, character_id, action_key)
    DO UPDATE SET favorite = EXCLUDED.favorite, updated_at = now(), updated_by = EXCLUDED.updated_by;

-- name: UseAction :exec
INSERT INTO dnd_vtt.character_action (campaign_id, character_id, action_key, used_at, created_by, updated_by)
VALUES (@campaign_id::uuid, @character_id::uuid, @action_key::varchar, now(), @by::uuid, @by::uuid)
ON CONFLICT (campaign_id, character_id, action_key)
    DO UPDATE SET used_at = now(), updated_at = now(), updated_by = EXCLUDED.updated_by;

-- name: TableSpells :many
-- Catalog spells by id, or by slug or name in an edition (a feat's or trait's), for a character's lists.
SELECT s.id, s.name, s.slug, src.slug AS source_slug, s.level, s.dnd_version_year, s.is_ritual,
       s.activation_cost, s.activation_amount, s.duration_kind, s.duration_amount, s.duration_unit, s.sustain,
       s.has_summon, s.area_shapes
FROM dnd.spell s
JOIN dnd.source src ON src.id = s.source_id
WHERE s.deleted_at IS NULL
  AND (s.id = ANY(@ids::uuid[])
       OR (s.dnd_version_year = @year::int AND (s.slug = ANY(@slugs::text[]) OR lower(s.name) = ANY(@names::text[]))))
ORDER BY s.level, s.name, s.id;

-- name: SetSpellClock :execrows
-- An active spell's deadline in a fight (null: not counting down; the table's), and the rounds it has left after
-- one (the game's).
WITH spell AS (
    UPDATE dnd.active_spell SET rounds_left = sqlc.narg(rounds_left)::int, updated_at = now(), updated_by = @by::uuid
    WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
    RETURNING id
)
UPDATE dnd_vtt.active_spell_table SET deadline = sqlc.narg(deadline)::jsonb, updated_at = now(), updated_by = @by::uuid
WHERE active_spell_id IN (SELECT id FROM spell);

-- name: MonsterActions :one
-- A catalog monster's actions, bonus actions and reactions, from its stat block.
SELECT jsonb_build_object('actions', stat_block -> 'actions', 'bonus_actions', stat_block -> 'bonus_actions',
                          'reactions', stat_block -> 'reactions')::jsonb AS actions
FROM dnd.monster WHERE id = @id::uuid;
