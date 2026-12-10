-- The DM's curtain (docs/vtt/lld-dnd.md, "DM curtain"): players behind it see no scene and are sent no scene
-- events. Campaign-wide, so a player who joins while it's down is behind it too, with the players it's lifted
-- for as exceptions. curtain_seq is the seq of its last change: a player's stream replaying from before it
-- reloads instead, so a replay can't show what happened behind it.
ALTER TABLE dnd_vtt.campaign_state
    ADD COLUMN curtain boolean DEFAULT false NOT NULL,
    ADD COLUMN curtain_seq bigint DEFAULT 0 NOT NULL;
-- cleared for everyone when the curtain goes up
ALTER TABLE dnd_vtt.member_state ADD COLUMN curtain_lifted boolean DEFAULT false NOT NULL;
