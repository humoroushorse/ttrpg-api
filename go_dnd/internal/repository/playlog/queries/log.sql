-- The play log (internal/campaignlog): a campaign's, or a character with no campaign's own (campaign_id null). Who sees an entry, as in campaignlog.visible: everyone (all), the DMs
-- (dms), whoever wrote it (self, self_dms, users), the DMs too (self_dms), and a whisper's recipients (users).

-- name: AddLogEntry :one
INSERT INTO dnd.play_log (campaign_id, kind, encounter_id, audience, recipients, character_id, speaker, body,
                              payload, op_id, created_by, updated_by)
VALUES (@campaign_id::uuid, @kind::text, sqlc.narg('encounter_id')::uuid, @audience::text, @recipients::uuid[],
        sqlc.narg('character_id')::uuid, @speaker::text, @body::text, @payload::jsonb, sqlc.narg('op_id')::uuid,
        sqlc.narg('user_id')::uuid, sqlc.narg('user_id')::uuid)
RETURNING *;

-- name: LogEntryByOp :one
-- A message already written for this operation id (a send retried).
SELECT * FROM dnd.play_log WHERE op_id = @op_id::uuid AND campaign_id = @campaign_id::uuid;

-- name: LogEntry :one
SELECT * FROM dnd.play_log WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: LogPage :many
-- The entries the viewer may see, newest first: before an entry (older ones, scrolling up) or after one (what came
-- while a stream was away), of the kinds asked for (none: every kind), and outside fights only when asked.
SELECT * FROM dnd.play_log
WHERE campaign_id = @campaign_id::uuid
  AND (sqlc.narg('before')::uuid IS NULL OR id < sqlc.narg('before')::uuid)
  AND (sqlc.narg('after')::uuid IS NULL OR id > sqlc.narg('after')::uuid)
  AND (cardinality(@kinds::text[]) = 0 OR kind = ANY (@kinds::text[]))
  AND (NOT @campaign_only::boolean OR encounter_id IS NULL)
  AND (audience = 'all'
       OR (audience IN ('dms', 'self_dms') AND @dm::boolean)
       OR (audience IN ('self', 'self_dms', 'users') AND created_by = @viewer_id::uuid)
       OR (audience = 'users' AND @viewer_id::uuid = ANY (recipients)))
ORDER BY id DESC
LIMIT @page_size::integer;

-- name: EditLogEntry :one
UPDATE dnd.play_log
SET body = @body::text, edited_at = now(), updated_at = now(), updated_by = @user_id::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid
RETURNING *;

-- name: DeleteLogEntry :execrows
DELETE FROM dnd.play_log WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid;

-- name: ClearLog :execrows
-- A DM's clear: the kinds asked for (none: every kind), outside fights only when asked, older than some days when
-- asked (0: any age).
DELETE FROM dnd.play_log
WHERE campaign_id = @campaign_id::uuid
  AND (cardinality(@kinds::text[]) = 0 OR kind = ANY (@kinds::text[]))
  AND (NOT @campaign_only::boolean OR encounter_id IS NULL)
  AND (@older_than_days::integer = 0 OR created_at < now() - make_interval(days => @older_than_days::integer));

-- name: RecentWrites :one
-- How many messages, dice panel rolls and sheet rolls someone wrote in the campaign in the last 10 seconds (the
-- rate limit).
SELECT count(*)::integer AS writes
FROM dnd.play_log
WHERE created_by = @user_id::uuid
  AND created_at > now() - interval '10 seconds'
  AND campaign_id = @campaign_id::uuid
  AND (kind = 'chat' OR payload ->> 'source' IN ('dice', 'sheet'));

-- name: Speaker :one
-- Who someone is in the campaign's log: their name, and the live characters they own in it (a player with one
-- speaks as it; with one, the smallest id and name are its own).
SELECT coalesce(u.username, '')::text AS username,
       count(c.id)::integer AS characters,
       coalesce(min(c.id::text), '')::text AS character_id,
       coalesce(min(c.name), '')::text AS character_name
FROM dnd."user" u
LEFT JOIN dnd.campaign_character cc ON cc.campaign_id = @campaign_id::uuid
LEFT JOIN dnd."character" c ON c.id = cc.character_id AND c.owner_id = u.id AND c.deleted_at IS NULL
WHERE u.id = @user_id::uuid
GROUP BY u.username;

-- name: MemberIDs :many
SELECT user_id FROM dnd.campaign_member WHERE campaign_id = @campaign_id::uuid;

-- name: RollShare :one
SELECT roll_share FROM dnd.campaign_member WHERE campaign_id = @campaign_id::uuid AND user_id = @user_id::uuid;

-- name: SetRollShare :execrows
UPDATE dnd.campaign_member
SET roll_share = @roll_share::text, updated_at = now(), updated_by = @user_id::uuid
WHERE campaign_id = @campaign_id::uuid AND user_id = @user_id::uuid;

-- name: TryLogJobLock :one
-- Whether this transaction got the trim's lock (released when it ends): every pod runs the daily job, one does it.
SELECT pg_try_advisory_xact_lock(@key::bigint) AS locked;

-- name: TrimPrivateLog :execrows
DELETE FROM dnd.play_log
WHERE audience IN ('self', 'self_dms', 'users')
  AND created_at < now() - make_interval(days => @keep_days::integer);

-- name: TrimOldLog :execrows
DELETE FROM dnd.play_log WHERE created_at < now() - make_interval(days => @keep_days::integer);

-- name: TrimLongLogs :execrows
-- Each campaign, and each character's own log, keeps its newest entries outside fights; a fight's go when it ends.
DELETE FROM dnd.play_log l
USING (
    SELECT ranked.id
    FROM (
        SELECT e.id, row_number() OVER (PARTITION BY e.campaign_id, CASE WHEN e.campaign_id IS NULL THEN e.character_id END
                                  ORDER BY e.id DESC) AS place
        FROM dnd.play_log e
        WHERE e.encounter_id IS NULL
    ) ranked
    WHERE ranked.place > @keep_entries::integer
) old
WHERE l.id = old.id;

-- name: CharacterSpeaker :one
-- A character as the log names it, and whose it is (whose rolls they are).
SELECT name, owner_id FROM dnd."character" WHERE id = @id::uuid;

-- name: DiceRollEntries :many
-- The dice panel's rolls the viewer may see, newest first.
SELECT * FROM dnd.play_log
WHERE campaign_id = @campaign_id::uuid
  AND kind = 'rolls'
  AND payload ->> 'source' = 'dice'
  AND (audience = 'all'
       OR (audience IN ('dms', 'self_dms') AND @dm::boolean)
       OR (audience IN ('self', 'self_dms', 'users') AND created_by = @viewer_id::uuid)
       OR (audience = 'users' AND @viewer_id::uuid = ANY (recipients)))
ORDER BY id DESC
LIMIT @page_size::integer;

-- name: EncounterSpellsCast :one
SELECT count(*)::integer AS spells
FROM dnd.play_log
WHERE encounter_id = @encounter_id::uuid AND kind = 'spells' AND payload ->> 'spell' IS NOT NULL;

-- name: DeleteEncounterLog :execrows
-- A fight's entries, when it ends (its summary takes their place).
DELETE FROM dnd.play_log WHERE encounter_id = @encounter_id::uuid;

-- name: OwnedCampaignCharacter :one
-- A live character of the campaign's that the user owns: what they may speak as.
SELECT c.name
FROM dnd."character" c
JOIN dnd.campaign_character cc ON cc.character_id = c.id AND cc.campaign_id = @campaign_id::uuid
WHERE c.id = @id::uuid AND c.owner_id = @user_id::uuid AND c.deleted_at IS NULL;

-- name: CampaignCharacterName :one
-- A live character of the campaign's, whoever owns it: what a DM may roll for.
SELECT c.name
FROM dnd."character" c
JOIN dnd.campaign_character cc ON cc.character_id = c.id AND cc.campaign_id = @campaign_id::uuid
WHERE c.id = @id::uuid AND c.deleted_at IS NULL;

-- name: SetLogDamageEntry :one
-- An attack roll gets its damage roll, once: no row when it has one already (two clicks at once).
UPDATE dnd.play_log
SET payload = jsonb_set(payload, '{damage_entry_id}', to_jsonb(@damage_entry_id::uuid)),
    updated_at = now(), updated_by = @user_id::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid AND payload ->> 'damage_entry_id' IS NULL
RETURNING *;

-- name: SetLogEntryRoll :one
-- A roll's entry with a die added after the roll; no row when it changed since it was read (two clicks at once).
UPDATE dnd.play_log
SET payload = @payload::jsonb, body = @body::text, updated_at = now(), updated_by = @user_id::uuid
WHERE id = @id::uuid AND campaign_id = @campaign_id::uuid AND payload = @before::jsonb
RETURNING *;
-- A character's own log (no campaign): the rolls made from its sheet, seen by its owner and editors.

-- name: AddCharacterLogEntry :one
INSERT INTO dnd.play_log (campaign_id, kind, audience, character_id, speaker, body, payload, op_id, created_by,
                          updated_by)
VALUES (NULL, @kind::text, 'all', @character_id::uuid, @speaker::text, @body::text, @payload::jsonb,
        sqlc.narg('op_id')::uuid, sqlc.narg('user_id')::uuid, sqlc.narg('user_id')::uuid)
RETURNING *;

-- name: CharacterLogEntryByOp :one
SELECT * FROM dnd.play_log WHERE op_id = @op_id::uuid AND campaign_id IS NULL AND character_id = @character_id::uuid;

-- name: CharacterLogEntry :one
SELECT * FROM dnd.play_log WHERE id = @id::uuid AND campaign_id IS NULL AND character_id = @character_id::uuid;

-- name: CharacterLogPage :many
SELECT * FROM dnd.play_log
WHERE campaign_id IS NULL AND character_id = @character_id::uuid
  AND (sqlc.narg('before')::uuid IS NULL OR id < sqlc.narg('before')::uuid)
  AND (sqlc.narg('after')::uuid IS NULL OR id > sqlc.narg('after')::uuid)
  AND (cardinality(@kinds::text[]) = 0 OR kind = ANY (@kinds::text[]))
ORDER BY id DESC
LIMIT @page_size::integer;

-- name: CharacterRecentWrites :one
-- How many rolls someone wrote to characters' own logs in the last 10 seconds (the rate limit).
SELECT count(*)::integer AS writes
FROM dnd.play_log
WHERE created_by = @user_id::uuid AND created_at > now() - interval '10 seconds' AND campaign_id IS NULL;

-- name: SetCharacterLogDamageEntry :one
-- An attack roll in a character's own log gets its damage roll, once.
UPDATE dnd.play_log
SET payload = jsonb_set(payload, '{damage_entry_id}', to_jsonb(@damage_entry_id::uuid)),
    updated_at = now(), updated_by = @user_id::uuid
WHERE id = @id::uuid AND campaign_id IS NULL AND character_id = @character_id::uuid
  AND payload ->> 'damage_entry_id' IS NULL
RETURNING *;
-- name: SetCharacterLogEntryRoll :one
-- SetLogEntryRoll in a character's own log.
UPDATE dnd.play_log
SET payload = @payload::jsonb, body = @body::text, updated_at = now(), updated_by = @user_id::uuid
WHERE id = @id::uuid AND campaign_id IS NULL AND character_id = @character_id::uuid AND payload = @before::jsonb
RETURNING *;
