-- Shared measures (docs/vtt/lld-core.md, "Measures"): the one measure each user shows everyone at the table, kept
-- until they clear it, show another, or leave its scene. measure is the client's VttMeasure (kind, from, to, stops, a
-- path's squares), checked by the API. Rows are deleted outright, not soft-deleted: a measure is as passing as a ping.
CREATE TABLE dnd_vtt.scene_measure (
    campaign_id uuid NOT NULL,
    user_id uuid NOT NULL,
    scene_id uuid NOT NULL,
    measure jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    -- one a user: showing another, anywhere, replaces it
    CONSTRAINT pk_scene_measure PRIMARY KEY (campaign_id, user_id),
    CONSTRAINT ck_scene_measure_measure CHECK (jsonb_typeof(measure) = 'object'),
    CONSTRAINT fk_scene_measure_scene FOREIGN KEY (campaign_id, scene_id) REFERENCES dnd_vtt.scene(campaign_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_scene_measure_user FOREIGN KEY (user_id) REFERENCES dnd."user"(id) ON DELETE CASCADE,
    CONSTRAINT fk_scene_measure_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_scene_measure_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
-- a scene's measures, read with its tokens
CREATE INDEX ix_dnd_vtt_scene_measure_scene_id ON dnd_vtt.scene_measure USING btree (scene_id);
