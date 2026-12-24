-- The previous release joins an endpoint at once and knows no reservation.
--
-- It cannot complete a reservation that is still open; stepping back refuses
-- while one exists.

-- guard:begin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pending_joins WHERE status = 'reserved') THEN
        RAISE EXCEPTION 'a join is still open: the previous release cannot complete it';
    END IF;
END $$;
-- guard:end

DROP TABLE IF EXISTS pending_joins;
ALTER TABLE endpoints DROP COLUMN IF EXISTS session_first_reading_at;
