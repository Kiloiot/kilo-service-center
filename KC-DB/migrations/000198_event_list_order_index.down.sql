-- Drops the event list's order index without holding back writes to system_events.
DROP INDEX CONCURRENTLY IF EXISTS idx_system_events_tenant_order;
