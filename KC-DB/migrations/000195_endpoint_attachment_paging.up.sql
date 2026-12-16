-- Index the attachments the service center sends a connecting base station.
--
-- All base stations of a service center form one radio network, so a
-- connecting station is sent the attachment of every tenant's attached
-- endpoint (BSSCI §3.8, RADIO §3.7.1.2) and a resumed one the detachment of
-- every endpoint detached while it was away (BSSCI §3.9). Reconciliation
-- reads them a page at a time in ascending id per ep_status; the index serves
-- those pages without a sort of the whole endpoints table.
--
-- last_attached_bs_eui now names the station that last heard the endpoint:
-- the one that served its over-the-air attach or delivered its latest stored
-- uplink. Until one has, the first station to complete the endpoint's attach
-- propagate is recorded, so its downlinks have a station to wait at. A detach
-- propagate no longer writes it. The values stay; only the comment changes.
--
-- Locking: CREATE INDEX scans endpoints once while it holds a SHARE lock,
-- holding back endpoint writes until it commits.
--
-- Idempotent: the index is created only when missing.

CREATE INDEX IF NOT EXISTS idx_endpoints_ep_status_id ON endpoints (ep_status, id);

COMMENT ON COLUMN endpoints.last_attached_bs_eui IS
    'Base station (8-byte big-endian EUI) that last heard the endpoint (its over-the-air attach or latest stored uplink), else the first to complete its attach propagate';
