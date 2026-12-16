-- A personal API key belongs to its owner: deleting the user deletes the key,
-- instead of the key blocking the deletion and outliving the account.
ALTER TABLE identity.api_keys DROP CONSTRAINT api_keys_user_id_fkey;
ALTER TABLE identity.api_keys
    ADD CONSTRAINT api_keys_user_id_fkey
    FOREIGN KEY (user_id) REFERENCES identity.users(id) ON DELETE CASCADE;
