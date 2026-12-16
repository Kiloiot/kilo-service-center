-- The public.users compatibility view depends on the column, so it is dropped
-- first and recreated afterwards. Restoring the subject's uniqueness fails
-- while two accounts hold the same subject from different providers.
DROP VIEW IF EXISTS public.users;

DROP INDEX IF EXISTS identity.uq_users_external_identity;

ALTER TABLE identity.users DROP COLUMN IF EXISTS external_provider_type;

ALTER TABLE identity.users ADD CONSTRAINT users_external_id_key UNIQUE (external_id);

CREATE VIEW public.users AS SELECT * FROM identity.users;
