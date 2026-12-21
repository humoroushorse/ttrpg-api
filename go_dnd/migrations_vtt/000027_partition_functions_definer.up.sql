-- The event log's monthly partitions are made and dropped by go_dnd's server every day
-- (create_event_partitions, drop_event_partitions), but the server may connect with a role that can only read and
-- write rows. These two run with the rights of their owner, the role that ran this migration, so they can create
-- and drop the partitions; the search_path is fixed so a caller can't put its own objects in their way.
-- Nobody may call them by default: the deployment grants EXECUTE to the server's role.
ALTER FUNCTION dnd_vtt.create_event_partitions(integer) SECURITY DEFINER SET search_path = pg_catalog, dnd_vtt;
ALTER FUNCTION dnd_vtt.drop_event_partitions(interval) SECURITY DEFINER SET search_path = pg_catalog, dnd_vtt;
REVOKE EXECUTE ON FUNCTION dnd_vtt.create_event_partitions(integer) FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION dnd_vtt.drop_event_partitions(interval) FROM PUBLIC;
