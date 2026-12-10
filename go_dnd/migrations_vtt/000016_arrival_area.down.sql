-- Back to a rectangle: each arrival area's bounding box.
UPDATE dnd_vtt.scene s
SET settings = s.settings || jsonb_build_object('arrival_zone', jsonb_build_object(
        'x', b.x0, 'y', b.y0, 'width', b.x1 - b.x0 + 1, 'height', b.y1 - b.y0 + 1))
FROM (
    SELECT a.scene_id, min((run ->> 1)::int) AS x0, max((run ->> 2)::int) AS x1,
           min((run ->> 0)::int) AS y0, max((run ->> 0)::int) AS y1
    FROM dnd_vtt.scene_area a, jsonb_array_elements(a.cells) AS run
    WHERE a.kind = 'arrival'
    GROUP BY a.scene_id
) b
WHERE s.id = b.scene_id;
DELETE FROM dnd_vtt.scene_area WHERE kind = 'arrival';
DROP INDEX IF EXISTS dnd_vtt.uq_scene_area_scene_id_arrival;
