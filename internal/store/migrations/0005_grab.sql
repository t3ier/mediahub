-- M4/M5 : téléchargements pilotés par mediahub, liste de blocage, historique.
-- Le média est désigné par (kind, media_src_id) et non par media.id : un réimport de la bibliothèque
-- (import-arr) recrée les lignes de `media` et ferait perdre le lien.
CREATE TABLE download (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('series','movie')),
  media_src_id INTEGER NOT NULL,
  season INTEGER,
  episodes TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  indexer TEXT NOT NULL,
  info_hash TEXT NOT NULL,
  category TEXT NOT NULL,
  tag TEXT NOT NULL DEFAULT '',
  quality TEXT NOT NULL DEFAULT '',
  quality_id INTEGER NOT NULL DEFAULT 0,
  formats TEXT NOT NULL DEFAULT '[]',   -- identifiants des formats personnalisés (JSON)
  languages TEXT NOT NULL DEFAULT '[]',
  score INTEGER NOT NULL DEFAULT 0,
  size INTEGER NOT NULL DEFAULT 0,
  seed_minutes INTEGER NOT NULL DEFAULT 0,   -- 0 : ne jamais retirer automatiquement
  state TEXT NOT NULL CHECK (state IN ('dry_run','grabbed','downloading','completed','quarantine','imported','failed','removed')),
  detail TEXT NOT NULL DEFAULT '',
  release_id INTEGER,
  grabbed_at TEXT NOT NULL,
  completed_at TEXT NOT NULL DEFAULT '',
  imported_at TEXT NOT NULL DEFAULT '',
  removed_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX download_media ON download(kind, media_src_id);
CREATE INDEX download_state ON download(state);
-- Un même torrent ne peut pas être suivi deux fois (hors simulations et états terminaux).
CREATE UNIQUE INDEX download_hash_live ON download(info_hash) WHERE state IN ('grabbed','downloading','completed','imported');

CREATE TABLE blocklist (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL,
  media_src_id INTEGER NOT NULL,
  indexer TEXT NOT NULL,
  title TEXT NOT NULL,
  info_hash TEXT NOT NULL DEFAULT '',
  reason TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX blocklist_media ON blocklist(kind, media_src_id);

CREATE TABLE history (
  id INTEGER PRIMARY KEY,
  at TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT '',
  media_src_id INTEGER NOT NULL DEFAULT 0,
  event TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT ''
);
CREATE INDEX history_at ON history(at);
