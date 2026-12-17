-- A provider's subject is unique only within that provider, so an account is
-- linked to the provider and subject together. external_provider_type is NULL
-- when the account has no external identity, or when its link was stored
-- before the provider was recorded: the provider cannot be derived from stored
-- data, and such a link is completed by the next sign-in that presents the
-- same subject with the account's verified email.
ALTER TABLE identity.users
    ADD COLUMN external_provider_type varchar(32),
    ADD CONSTRAINT users_external_provider_type_check
        CHECK (external_provider_type IN ('oidc', 'oauth2')),
    ADD CONSTRAINT users_external_provider_type_subject
        CHECK (external_provider_type IS NULL OR external_id IS NOT NULL);

ALTER TABLE identity.users DROP CONSTRAINT users_external_id_key;

-- NULLS NOT DISTINCT keeps the links stored without a provider unique by subject.
CREATE UNIQUE INDEX uq_users_external_identity
    ON identity.users (external_provider_type, external_id) NULLS NOT DISTINCT
    WHERE external_id IS NOT NULL;

CREATE OR REPLACE VIEW public.users AS SELECT * FROM identity.users;
