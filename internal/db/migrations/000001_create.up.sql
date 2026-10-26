BEGIN;

-- ============================================================
-- 文件表
-- ============================================================
CREATE TABLE IF NOT EXISTS file_metas
(
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    slug         TEXT        NOT NULL UNIQUE,
    sha512       TEXT        NOT NULL,
    filename     TEXT        NOT NULL DEFAULT '',
    description  TEXT        NOT NULL DEFAULT '',
    content_type TEXT        NOT NULL DEFAULT 'application/octet-stream',
    user_id      BIGINT,
    app_id       BIGINT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS file_metas_sha512_idx
    ON file_metas (sha512);

CREATE INDEX IF NOT EXISTS file_metas_created_at_idx
    ON file_metas (created_at DESC);

CREATE INDEX IF NOT EXISTS file_metas_user_id_idx
    ON file_metas (user_id)
    WHERE user_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS file_metas_app_id_idx
    ON file_metas (app_id)
    WHERE app_id IS NOT NULL;

-- ============================================================
-- 文件封禁 file_bans
-- ============================================================
CREATE TABLE IF NOT EXISTS file_bans
(
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    file_id    BIGINT      NOT NULL REFERENCES file_metas (id) ON DELETE CASCADE,
    user_id    BIGINT,
    comment    TEXT        NOT NULL DEFAULT '',
    banned_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS file_bans_active_file_id_idx
    ON file_bans (file_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS file_bans_file_id_idx
    ON file_bans (file_id);

CREATE INDEX IF NOT EXISTS file_bans_deleted_at_idx
    ON file_bans (deleted_at);

COMMIT;
