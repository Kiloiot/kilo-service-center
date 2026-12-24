-- The previous release knows one set of rules, and no setup or session numbers.
--
-- It cannot keep an endpoint on the new rules or draining, an approval, or an
-- erased application key; stepping back refuses while any of them exists.
-- Setup and session numbers are rebuilt by the up script and never refuse.

-- guard:begin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM endpoints WHERE rules_status <> 'previous') THEN
        RAISE EXCEPTION 'endpoints are draining or follow the new rules';
    END IF;
    IF EXISTS (SELECT 1 FROM endpoint_activations) THEN
        RAISE EXCEPTION 'approvals to move endpoints to the new rules exist';
    END IF;
    IF EXISTS (SELECT 1 FROM endpoints
               WHERE application_key_status = 'needs_new_key'
                  OR (application_key_status = 'ready' AND app_key IS NULL)) THEN
        RAISE EXCEPTION 'an application key was erased';
    END IF;
END $$;
-- guard:end

DROP TABLE IF EXISTS endpoint_activations;
ALTER TABLE endpoints
    DROP COLUMN IF EXISTS rules_status,
    DROP COLUMN IF EXISTS application_key_status,
    DROP COLUMN IF EXISTS session_number,
    DROP COLUMN IF EXISTS setup_number;
