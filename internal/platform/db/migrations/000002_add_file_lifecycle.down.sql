BEGIN;

DROP INDEX IF EXISTS file_metas_slug_pattern_idx;
DROP INDEX IF EXISTS file_metas_public_idx;
DROP INDEX IF EXISTS file_metas_user_unmanaged_size_idx;
DROP INDEX IF EXISTS file_metas_user_unmanaged_idx;

ALTER TABLE file_metas
    DROP CONSTRAINT IF EXISTS chk_file_metas_size_nonnegative,
    DROP CONSTRAINT IF EXISTS chk_file_metas_unmanaged_owner,
    DROP CONSTRAINT IF EXISTS chk_file_metas_managed_visibility;

ALTER TABLE file_metas
    DROP COLUMN IF EXISTS size_bytes,
    DROP COLUMN IF EXISTS visibility,
    DROP COLUMN IF EXISTS managed;

COMMIT;
