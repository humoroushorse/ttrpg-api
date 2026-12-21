-- name: AddDiceRoll :one
-- A dice panel roll, with who rolled it.
WITH roll AS (
    INSERT INTO dnd_vtt.dice_roll (campaign_id, user_id, expression, mode, terms, total, audience, created_by, updated_by)
    VALUES (@campaign_id::uuid, @user_id::uuid, @expression::text, @mode::text, @terms::jsonb, @total::integer,
            @audience::text, @user_id::uuid, @user_id::uuid)
    RETURNING id, campaign_id, user_id, expression, mode, terms, total, audience, created_at
)
SELECT roll.id, roll.user_id, roll.expression, roll.mode, roll.terms, roll.total, roll.audience, roll.created_at,
       u.username
FROM roll
JOIN dnd."user" u ON u.id = roll.user_id;

-- name: TrimDiceRolls :exec
-- The table keeps its newest rolls; the rest go.
DELETE FROM dnd_vtt.dice_roll
WHERE campaign_id = @campaign_id::uuid
  AND id NOT IN (
      SELECT keep.id FROM dnd_vtt.dice_roll keep
      WHERE keep.campaign_id = @campaign_id::uuid
      ORDER BY keep.created_at DESC, keep.id DESC
      LIMIT @kept::integer
  );

-- name: DiceRolls :many
-- The table's rolls the viewer may see, newest first: everyone's, their own, and to the DMs when they're one.
SELECT r.id, r.user_id, r.expression, r.mode, r.terms, r.total, r.audience, r.created_at, u.username
FROM dnd_vtt.dice_roll r
JOIN dnd."user" u ON u.id = r.user_id
WHERE r.campaign_id = @campaign_id::uuid
  AND (r.audience = 'all' OR r.user_id = @viewer_id::uuid OR (r.audience = 'self_dms' AND @dm::boolean))
ORDER BY r.created_at DESC, r.id DESC
LIMIT @kept::integer;
