-- Drop the reconciliation paging index and restore the earlier comment of
-- last_attached_bs_eui. The column values carry over unchanged.

DROP INDEX IF EXISTS idx_endpoints_ep_status_id;

COMMENT ON COLUMN endpoints.last_attached_bs_eui IS 'Last BS EUI for attach/detach propagate (8-byte big-endian BYTEA)';
