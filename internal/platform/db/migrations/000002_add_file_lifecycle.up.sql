BEGIN;

-- ============================================================
-- 文件生命周期：managed / unmanaged、可见性、大小
-- ============================================================
ALTER TABLE file_metas
    ADD COLUMN managed    BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN visibility TEXT,
    ADD COLUMN size_bytes BIGINT NOT NULL DEFAULT 0;

ALTER TABLE file_metas
    ADD CONSTRAINT chk_file_metas_managed_visibility CHECK (
        (managed AND visibility IS NULL)
        OR (NOT managed AND visibility IN ('public', 'private'))
    ),
    ADD CONSTRAINT chk_file_metas_unmanaged_owner CHECK (
        managed OR user_id IS NOT NULL
    ),
    ADD CONSTRAINT chk_file_metas_size_nonnegative CHECK (size_bytes >= 0);

CREATE INDEX IF NOT EXISTS file_metas_user_unmanaged_idx
    ON file_metas (user_id, created_at DESC, id DESC)
    WHERE managed = FALSE;

CREATE INDEX IF NOT EXISTS file_metas_user_unmanaged_size_idx
    ON file_metas (user_id) INCLUDE (size_bytes)
    WHERE managed = FALSE;

CREATE INDEX IF NOT EXISTS file_metas_public_idx
    ON file_metas (created_at DESC, id DESC)
    WHERE managed = FALSE AND visibility = 'public';

CREATE INDEX IF NOT EXISTS file_metas_slug_pattern_idx
    ON file_metas (slug text_pattern_ops);

COMMIT;
