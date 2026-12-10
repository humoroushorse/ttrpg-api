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
       cs.death_failures, cs.concentrating_on,
       dnd_vtt.character_players_at(t.campaign_id, COALESCE(t.character_id, t.controller_character_id))::uuid[] AS players_at
FROM dnd_vtt.scene_token t
LEFT JOIN dnd."character" c ON c.id = t.character_id
LEFT JOIN dnd_vtt.character_state cs ON cs.campaign_id = t.campaign_id AND cs.character_id = t.character_id
WHERE t.scene_id = @scene_id::uuid AND (t.character_id IS NULL OR c.deleted_at IS NULL)
ORDER BY t.created_at, t.id;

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
       cs.death_failures, cs.concentrating_on,
       dnd_vtt.character_players_at(t.campaign_id, COALESCE(t.character_id, t.controller_character_id))::uuid[] AS players_at
FROM dnd_vtt.scene_token t
LEFT JOIN dnd."character" c ON c.id = t.character_id
LEFT JOIN dnd_vtt.character_state cs ON cs.campaign_id = t.campaign_id AND cs.character_id = t.character_id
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

-- name: CharacterState :one
-- A character's play state in its campaign. No row: never changed (full hit points, no effects).
SELECT hp_current, hp_max, hp_temp, armor_class, effects, exhaustion, death_successes, death_failures,
       concentrating_on
FROM dnd_vtt.character_state
WHERE campaign_id = @campaign_id::uuid AND character_id = @character_id::uuid;

-- name: SaveCharacterState :exec
INSERT INTO dnd_vtt.character_state (campaign_id, character_id, hp_current, hp_max, hp_temp, armor_class,
                                     effects, exhaustion, death_successes, death_failures, concentrating_on,
                                     created_by, updated_by)
VALUES (@campaign_id::uuid, @character_id::uuid, sqlc.narg(hp_current)::int, sqlc.narg(hp_max)::int,
        @hp_temp::int, sqlc.narg(armor_class)::int, @effects::jsonb, @exhaustion::smallint,
        @death_successes::smallint, @death_failures::smallint, sqlc.narg(concentrating_on)::varchar,
        @by::uuid, @by::uuid)
ON CONFLICT (campaign_id, character_id) DO UPDATE
SET hp_current = EXCLUDED.hp_current, hp_max = EXCLUDED.hp_max, hp_temp = EXCLUDED.hp_temp,
    armor_class = EXCLUDED.armor_class, effects = EXCLUDED.effects, exhaustion = EXCLUDED.exhaustion,
    death_successes = EXCLUDED.death_successes, death_failures = EXCLUDED.death_failures,
    concentrating_on = EXCLUDED.concentrating_on, updated_at = now(), updated_by = EXCLUDED.updated_by;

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
SELECT character_id FROM dnd_vtt.character_state
WHERE campaign_id = @campaign_id::uuid AND effects <> '[]'::jsonb AND effects @> @pattern::jsonb;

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
    moved_away = @moved_away::bool, updated_at = now(), updated_by = @by::uuid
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
                                cell_count, caster_character_id, spell_name, created_by, updated_by)
VALUES (@campaign_id::uuid, @scene_id::uuid, @kind::varchar, @name::varchar, sqlc.narg(description)::varchar,
        @active::bool, @shown::bool, @difficult::bool, @cells::jsonb, @cell_count::int,
        sqlc.narg(caster_character_id)::uuid, sqlc.narg(spell_name)::varchar, @by::uuid, @by::uuid)
RETURNING *;

-- name: UpdateArea :one
-- The command merges into the current row first, so a null description means "the kind's".
UPDATE dnd_vtt.scene_area
SET name = @name::varchar, description = sqlc.narg(description)::varchar, active = @active::bool,
    shown = @shown::bool, difficult = @difficult::bool, cells = @cells::jsonb, cell_count = @cell_count::int,
    spell_name = sqlc.narg(spell_name)::varchar, updated_at = now(), updated_by = @by::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
RETURNING *;

-- name: RemoveArea :exec
DELETE FROM dnd_vtt.scene_area WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: ArrivalArea :one
-- The scene's arrival zone when it's on; no row: none.
SELECT * FROM dnd_vtt.scene_area
WHERE scene_id = @scene_id::uuid AND campaign_id = @campaign_id::uuid AND kind = 'arrival' AND active;

-- name: SceneMeasures :many
-- A scene's shared measures, with who drew them.
SELECT m.user_id, m.measure, u.username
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
INSERT INTO dnd_vtt.scene_measure (campaign_id, user_id, scene_id, measure, created_by, updated_by)
VALUES (@campaign_id::uuid, @user_id::uuid, @scene_id::uuid, @measure::jsonb, @by::uuid, @by::uuid)
ON CONFLICT (campaign_id, user_id) DO UPDATE
SET scene_id = EXCLUDED.scene_id, measure = EXCLUDED.measure, updated_at = now(), updated_by = EXCLUDED.updated_by;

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
