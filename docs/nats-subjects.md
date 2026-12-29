# NATS subjects

Every subject any service publishes or subscribes to (`.kiro/steering/nats-messaging-patterns.md`).
Format: `service.entity.{id}.action`, lowercase, past tense, no user ids in the subject.

Every message carries `timestamp`, `trace_id` and `project_id` (the campaign or board id), plus
`user_id` when a user caused it.

## go_dnd

Core NATS only, no JetStream: Postgres holds the durable copy (`DECISIONS.md`, "Many go_dnd pods from
the start"). A pod subscribes to `dnd.campaign.{campaign_id}.table.*` while it has an open table stream
for that campaign, and unsubscribes when the last one closes. Nothing subscribes to all campaigns.

- `dnd.campaign.{campaign_id}.table.event_appended`: a saved table event committed, published by the pod
  that committed it, after the commit.
  - Payload: `{timestamp, trace_id, project_id, user_id, event: {seq, scene_id, type, audience, payload,
    created_at}}`. `event` is the `dnd_vtt.event` row, before any per-viewer filtering; only pods receive
    it. `audience` is `all`, `dms`, `self` (only `user_id`: a dice roll for themselves) or `self_dms` (`user_id`
    and the DMs: a roll or a measure shown to the DMs). `dice.rolled`, `play.updated`, `clock.changed`, `items.changed` and `items.recharged` have no `scene_id`; the items ones go to the character's editors and the DMs.
  - Subscribers deliver events in `seq` order. A gap means they read the missing ones from the log; a
    `seq` they already sent is dropped. Losing a message only delays it.
- `dnd.campaign.{campaign_id}.table.live_sent`: a ping, `measure.dragged` (a shared measure as it's dragged,
  about 10 a second per user), or `combatant.down` (a marker in a fight dropped to 0 hit points: a prompt for the
  DMs, audience `dms`). Never saved, no `seq`; a lost one is just gone.
  - Payload: `{timestamp, trace_id, project_id, user_id, scene_id, kind: "ping", cell: {x, y}}`; for
    `measure.dragged` the event with payload `{user_id, name, measure, audience}` (`measure` null: the drag ended;
    audience `all` or `self_dms`); for
    `combatant.down` the event with `audience: "dms"` and payload `{combatant_id, token_id}`.
- `dnd.campaign.{campaign_id}.inventory.changed`: the party's stash, its coins or a character's items changed (a
  move, a split, a DM's pin or quest flag), published by the pod that committed it, after the commit
  (`internal/campaignfeed`). A pod subscribes while it has a campaign stream open for that campaign
  (`GET /campaigns/{id}/events`), apart from the table's. Nothing is kept: a lost one is caught up when the view
  reads the inventory again.
  - Payload: `{type: "inventory.changed", campaign_id, kind, character_ids, message, by, op_id, at, trace_id}`
    (`op_id`: the write's `Op-Id` header). `kind` is
    `stash.added`, `stash.updated`, `stash.removed`, `item.moved`, `item.flagged`, `coins.moved` or `coins.split`.
    A quest item whose holder the DMs hide has no `message` or `character_ids`.
- `dnd.campaign.{campaign_id}.log.changed`: the campaign log (`dnd.campaign_log`) changed, published by the pod
  that committed it, after the commit (`internal/playlog`, through `internal/campaignfeed`). A pod subscribes
  with the inventory's subject while it has a campaign stream open for that campaign. Nothing is kept here: a view
  that missed one reads the entries after the newest it has (`GET /campaigns/{id}/log?after=`).
  - Payload: `{type, campaign_id, by, at, trace_id, entry | entry_id, for: {audience, author_id, recipients}}`.
    `type` is `log.added` or `log.updated` (with `entry`), `log.removed` (with `entry_id`) or `log.cleared` (a
    DM's clear: read the log again; no `for`). `for` is who the entry is for: `all`, `dms`, `self`, `self_dms`
    or `users` (a whisper: `author_id` and `recipients`). Each stream sends an event only to the members it's
    for, without `for`: the campaign's stream and the table's (no `id:`, so a table stream's cursor never moves).
- `dnd.campaign.{campaign_id}.character.changed`: characters' play changed (hit points, effects, slots, uses,
  concentration, active spells, Always on), published by the pod that committed it, after the commit: for every
  table write whose events changed a character (`tabletop.Table.Publish`), and for an Always on switch
  (`internal/characters`). A pod subscribes with the campaign's other subjects while it has a campaign stream open.
  Only the campaign's stream sends it; the table's has the table's own events. Nothing is kept: a sheet that missed
  one reads its card again when the stream reconnects.
  - Payload: `{type: "character.changed", campaign_id, character_ids, by, at}`: which characters, no more. A sheet
    showing one of them reads its card and roll situation again, through the routes' own access checks.
## go_sprint

Subscribed in `go_sprint/pkg/websocket/notifier.go`; their payloads aren't documented here yet.

- `sprint.{sprint_id}.workitem.created`, `.updated`, `.deleted`
- `sprint.{sprint_id}.sprint.created`, `.updated`, `.closed`
- `sprint.{sprint_id}.comment.added`, `.updated`, `.deleted`
