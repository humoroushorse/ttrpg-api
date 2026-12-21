GRANT EXECUTE ON FUNCTION dnd_vtt.create_event_partitions(integer) TO PUBLIC;
GRANT EXECUTE ON FUNCTION dnd_vtt.drop_event_partitions(interval) TO PUBLIC;
ALTER FUNCTION dnd_vtt.create_event_partitions(integer) SECURITY INVOKER RESET search_path;
ALTER FUNCTION dnd_vtt.drop_event_partitions(interval) SECURITY INVOKER RESET search_path;
