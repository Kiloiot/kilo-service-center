-- A message carries the session it was received in and, when its decoded text
-- holds a zero character, that text exactly: jsonb cannot store one, so
-- decoded_payload keeps the readable form and decoded_payload_exact the real
-- one. A delivery row says whether its message goes out with the reading id
-- and the first arrival time; rows queued before this migration keep the old
-- form.
--
-- The checks are NOT VALID on purpose: no earlier row has a session number, and
-- validating them would read both message tables in full while they are locked.

ALTER TABLE messages
    ADD COLUMN IF NOT EXISTS session_number BIGINT,
    ADD COLUMN IF NOT EXISTS decoded_payload_exact TEXT;
ALTER TABLE messages
    ADD CONSTRAINT messages_session_number_check CHECK (session_number >= 0) NOT VALID;
ALTER TABLE messages_archive
    ADD COLUMN IF NOT EXISTS session_number BIGINT,
    ADD COLUMN IF NOT EXISTS decoded_payload_exact TEXT;
ALTER TABLE messages_archive
    ADD CONSTRAINT messages_archive_session_number_check CHECK (session_number >= 0) NOT VALID;
ALTER TABLE message_delivery_outbox
    ADD COLUMN IF NOT EXISTS is_reading_identity BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN messages.session_number IS 'Over-the-air session of the endpoint the message was received in; NULL under the previous rules';
COMMENT ON COLUMN messages.decoded_payload_exact IS 'Decoded JSON text with its zero characters, set only when it has one';
COMMENT ON COLUMN message_delivery_outbox.is_reading_identity IS 'True when the delivery carries the reading id and the first arrival time';
