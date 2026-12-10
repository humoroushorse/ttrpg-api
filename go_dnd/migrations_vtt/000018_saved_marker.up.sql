-- Saved markers (docs/vtt/lld-dnd.md, "Saved markers"): a marker set up once (a goblin, a boss, a trap) and placed
-- again in any of the campaign's scenes. A placed one is a copy: changing this doesn't change those on the map. The
-- campaign's DMs share them; players never see them.
CREATE TABLE dnd_vtt.saved_marker (
    id uuid DEFAULT uuidv7() NOT NULL,
    campaign_id uuid NOT NULL,
    name character varying NOT NULL,
    -- what players see instead (null: the name; empty: only its number)
    player_name character varying,
    disposition character varying DEFAULT 'hostile' NOT NULL,
    player_disposition character varying,
    image_url character varying,
    size_cells double precision DEFAULT 1 NOT NULL,
    layer character varying DEFAULT 'tokens' NOT NULL,
    seen_by character varying DEFAULT 'everyone' NOT NULL,
    -- the catalog monster it came from, for its stat block
    monster_id uuid,
    hp_max integer,
    armor_class integer,
    -- the DM's order in the list
    sort_order integer DEFAULT 0 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    created_by uuid,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_by uuid,
    CONSTRAINT pk_saved_marker PRIMARY KEY (id),
    CONSTRAINT ck_saved_marker_name CHECK (char_length(name) BETWEEN 1 AND 200),
    CONSTRAINT ck_saved_marker_disposition CHECK (disposition IN ('party', 'friendly', 'neutral', 'hostile')),
    CONSTRAINT ck_saved_marker_player_disposition CHECK (player_disposition IN ('party', 'friendly', 'neutral', 'hostile')),
    CONSTRAINT ck_saved_marker_size CHECK (size_cells > 0),
    CONSTRAINT ck_saved_marker_layer CHECK (layer IN ('tokens', 'dm')),
    CONSTRAINT ck_saved_marker_seen_by CHECK (seen_by IN ('everyone', 'players_of_it')),
    CONSTRAINT ck_saved_marker_hp_max CHECK (hp_max > 0),
    CONSTRAINT ck_saved_marker_armor_class CHECK (armor_class >= 0),
    CONSTRAINT fk_saved_marker_campaign FOREIGN KEY (campaign_id) REFERENCES dnd.campaign(id) ON DELETE CASCADE,
    CONSTRAINT fk_saved_marker_monster FOREIGN KEY (monster_id) REFERENCES dnd.monster(id) ON DELETE SET NULL,
    CONSTRAINT fk_saved_marker_created_by_user FOREIGN KEY (created_by) REFERENCES dnd."user"(id) ON DELETE SET NULL,
    CONSTRAINT fk_saved_marker_updated_by_user FOREIGN KEY (updated_by) REFERENCES dnd."user"(id) ON DELETE SET NULL
);
-- a campaign's list, in the DM's order
CREATE INDEX ix_dnd_vtt_saved_marker_campaign_id ON dnd_vtt.saved_marker USING btree (campaign_id, sort_order);
-- the monster's foreign key
CREATE INDEX ix_dnd_vtt_saved_marker_monster_id ON dnd_vtt.saved_marker USING btree (monster_id)
    WHERE (monster_id IS NOT NULL);
