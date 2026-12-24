-- Drops the endpoint list's newest-reading index without holding back writes to messages.
DROP INDEX CONCURRENTLY IF EXISTS idx_messages_endpoint_received;
