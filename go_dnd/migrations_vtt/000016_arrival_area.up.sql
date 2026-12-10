-- The arrival zone becomes an area of kind arrival (docs/vtt/lld-dnd.md, "Areas"), so it can be any shape: each
-- scene's settings.arrival_zone rectangle turns into its cells, cut to the scene (and to the 10,000 cells an area
-- holds), and leaves the settings. One a scene.
CREATE UNIQUE INDEX uq_scene_area_scene_id_arrival ON dnd_vtt.scene_area USING btree (scene_id) WHERE (kind = 'arrival');

WITH zone AS (
    SELECT s.id, s.campaign_id,
           greatest((s.settings -> 'arrival_zone' ->> 'x')::int, 0) AS x0,
           greatest((s.settings -> 'arrival_zone' ->> 'y')::int, 0) AS y0,
           least((s.settings -> 'arrival_zone' ->> 'x')::int + (s.settings -> 'arrival_zone' ->> 'width')::int,
                 s.width_cells) - 1 AS x1,
           least((s.settings -> 'arrival_zone' ->> 'y')::int + (s.settings -> 'arrival_zone' ->> 'height')::int,
                 s.height_cells) - 1 AS y1
    FROM dnd_vtt.scene s
    WHERE jsonb_typeof(s.settings -> 'arrival_zone') = 'object'
), cut AS (
    SELECT id, campaign_id, x0, y0, x1, least(y1, y0 + 10000 / (x1 - x0 + 1) - 1) AS y1
    FROM zone
    WHERE x1 >= x0 AND y1 >= y0
)
INSERT INTO dnd_vtt.scene_area (campaign_id, scene_id, kind, name, active, shown, difficult, cells, cell_count)
SELECT c.campaign_id, c.id, 'arrival', 'Arrival zone', true, false, false,
       (SELECT jsonb_agg(jsonb_build_array(y, c.x0, c.x1) ORDER BY y) FROM generate_series(c.y0, c.y1) AS y),
       (c.x1 - c.x0 + 1) * (c.y1 - c.y0 + 1)
FROM cut c;

UPDATE dnd_vtt.scene SET settings = settings - 'arrival_zone' WHERE settings ? 'arrival_zone';
