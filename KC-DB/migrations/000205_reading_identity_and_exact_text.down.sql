-- The previous release stores the readable text only and sends every message in the old form.
--
-- It cannot rebuild exact decoded text, and it cannot send the reading id and first arrival time a
-- receiver was promised; stepping back refuses while either exists.

-- guard:begin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM messages WHERE decoded_payload_exact IS NOT NULL)
        OR EXISTS (SELECT 1 FROM messages_archive WHERE decoded_payload_exact IS NOT NULL) THEN
        RAISE EXCEPTION 'messages hold exact decoded text: the previous release cannot rebuild it';
    END IF;
    IF EXISTS (SELECT 1 FROM message_delivery_outbox WHERE is_reading_identity AND status = 'pending') THEN
        RAISE EXCEPTION 'a reading identity is still owed to a receiver';
    END IF;
END $$;
-- guard:end

ALTER TABLE message_delivery_outbox DROP COLUMN IF EXISTS is_reading_identity;
ALTER TABLE messages_archive DROP COLUMN IF EXISTS decoded_payload_exact, DROP COLUMN IF EXISTS session_number;
ALTER TABLE messages DROP COLUMN IF EXISTS decoded_payload_exact, DROP COLUMN IF EXISTS session_number;
