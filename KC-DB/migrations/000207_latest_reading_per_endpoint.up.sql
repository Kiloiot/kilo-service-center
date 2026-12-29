-- The endpoint list reads each endpoint's newest readings, newest first, for its
-- last-signal column; this index makes that one descent per endpoint instead of
-- a scan of its whole history.
--
-- Locking: CREATE INDEX CONCURRENTLY does not hold back writes to messages
-- while it builds. It cannot run inside a transaction block, so it must stay
-- the only statement in this file. If the build fails it leaves an INVALID index
-- of this name, which IF NOT EXISTS would then keep, and the version marked
-- dirty: drop the index by hand, force the version to 206, then migrate up.

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_messages_endpoint_received
    ON messages (ep_eui, received_at DESC, id DESC)
    WHERE command_type = 'ulData';
