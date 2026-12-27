-- Migrations en avant seulement, jamais modifiées après une release.
-- Règle de compatibilité : une version N reste compatible avec le schéma de N-1 (ajouter avant de supprimer).

CREATE TABLE user (
    id            INTEGER PRIMARY KEY,
    name          TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at    TEXT NOT NULL
);

CREATE TABLE session (
    id         TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
    csrf       TEXT NOT NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
);
CREATE INDEX idx_session_expires ON session(expires_at);

CREATE TABLE setting (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE job_run (
    name        TEXT PRIMARY KEY,
    last_run    TEXT NOT NULL,
    last_ok     INTEGER NOT NULL,
    last_detail TEXT NOT NULL DEFAULT ''
);
