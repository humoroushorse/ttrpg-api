-- Going through scene links (docs/vtt/lld-dnd.md, "Scene links", slice 2): a link the DM switches on sends a token
-- through as soon as a move ends on its tile, without the menu.
ALTER TABLE dnd_vtt.scene_link ADD COLUMN through_on_arrival boolean DEFAULT false NOT NULL;
