-- The event list cuts a page in its default order (occurred_at, recorded_at,
-- id, newest first). This index serves that order for one tenant, so a page,
-- however deep, is read from the index and only its own rows are fetched.
--
-- Locking: CREATE INDEX CONCURRENTLY does not hold back writes to system_events
-- while it builds. It cannot run inside a transaction block, so it must stay
-- the only statement in this file. If the build fails it leaves an INVALID index
-- of this name, which IF NOT EXISTS would then keep, and the version marked
-- dirty: drop the index by hand, force the version to 197, then migrate up.

CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_system_events_tenant_order
    ON system_events (tenant_id, occurred_at DESC, recorded_at DESC, id DESC);
