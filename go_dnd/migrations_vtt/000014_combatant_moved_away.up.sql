-- Away in a fight (docs/vtt/lld-dnd.md, "Away tokens"): the DM moved a combatant to the turn tracker's Away section.
-- It keeps its place and initiative but is out of the order, so turns skip it; coming back (its players return to
-- the scene, or the DM brings it back) clears its initiative, so it's asked again. A constant default, so adding
-- the column doesn't rewrite the table.
ALTER TABLE dnd_vtt.combatant ADD COLUMN moved_away boolean DEFAULT false NOT NULL;
