-- Scene links (docs/vtt/lld-dnd.md, "Scene links"): one tile to one tile, so a token can go through (stairs, a
-- well, a portal), on two of a campaign's scenes or both on one. A link and its two ends are separate rows so that a
-- unique index can hold a tile to one end, whichever end it is.
CREATE TABLE dnd_vtt.scene_link (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    -- what players get: hidden (only the DMs see it), shown (they see it; DMs send tokens through), usable (they
    -- send their own through too)
    players character varying DEFAULT 'shown' NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_scene_link PRIMARY KEY (id),
    -- the target of the ends' same-campaign foreign key
    CONSTRAINT uq_scene_link_campaign_id_id UNIQUE (campaign_id, id),
    CONSTRAINT ck_scene_link_players CHECK (players IN ('hidden', 'shown', 'usable')),
    CONSTRAINT fk_scene_link_campaign FOREIGN KEY (campaign_id) REFERENCES dnd.campaign(id) ON DELETE CASCADE,
    CONSTRAINT fk_scene_link_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_scene_link_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);

-- Always two a link. Side 0 is where it was made from; side 1, the far end, has no tile until the DM clicks one
-- (unfinished: only the DMs see it, and nothing goes through). Purging a scene takes its ends with it, and the trash
-- purge then deletes the links left with one (partitions.go), as a link can't be half there.
CREATE TABLE dnd_vtt.scene_link_end (
    link_id uuid NOT NULL,
    side smallint NOT NULL,
    campaign_id uuid NOT NULL,
    scene_id uuid NOT NULL,
    -- the tile, in whole cells from the scene's top left
    x integer,
    y integer,
    -- where it goes, as players on this end read it ("Upstairs")
    description character varying NOT NULL,
    CONSTRAINT pk_scene_link_end PRIMARY KEY (link_id, side),
    CONSTRAINT ck_scene_link_end_side CHECK (side IN (0, 1)),
    CONSTRAINT ck_scene_link_end_tile CHECK ((x IS NULL) = (y IS NULL) AND (side = 1 OR x IS NOT NULL)
                                             AND (x IS NULL OR (x >= 0 AND y >= 0))),
    CONSTRAINT ck_scene_link_end_description CHECK (char_length(description) BETWEEN 1 AND 200),
    CONSTRAINT fk_scene_link_end_link FOREIGN KEY (campaign_id, link_id) REFERENCES dnd_vtt.scene_link(campaign_id, id) ON DELETE CASCADE,
    -- trashing the scene keeps them (the link is hidden meanwhile); purging it takes them
    CONSTRAINT fk_scene_link_end_scene FOREIGN KEY (campaign_id, scene_id) REFERENCES dnd_vtt.scene(campaign_id, id) ON DELETE CASCADE
);
-- one end a tile; an unfinished far end has none, and nulls don't collide
CREATE UNIQUE INDEX uq_scene_link_end_tile ON dnd_vtt.scene_link_end USING btree (scene_id, x, y);
