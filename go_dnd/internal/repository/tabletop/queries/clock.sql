-- name: CampaignClock :one
-- The campaign's time in its world; no row: it was never set (day 1, morning).
SELECT day, minute, exact FROM dnd.campaign_clock WHERE campaign_id = @campaign_id::uuid;

-- name: SetCampaignClock :exec
INSERT INTO dnd.campaign_clock (campaign_id, day, minute, exact, created_by, updated_by)
VALUES (@campaign_id::uuid, @day::integer, @minute::smallint, @exact::boolean, @by::uuid, @by::uuid)
ON CONFLICT (campaign_id) DO UPDATE
SET day = EXCLUDED.day, minute = EXCLUDED.minute, exact = EXCLUDED.exact, updated_at = now(),
    updated_by = EXCLUDED.updated_by;
