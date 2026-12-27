-- Mode observation (M3) : releases vues dans les flux RSS, décisions calculées, et volume de requêtes.
-- Rien n'est téléchargé : les décisions de mediahub sont comparées à celles de Sonarr/Radarr (plan §6.3).
CREATE TABLE release (
  id INTEGER PRIMARY KEY,
  indexer TEXT NOT NULL,
  guid_hash TEXT NOT NULL,           -- SHA-1 du guid (le guid et les liens contiennent des clés : jamais stockés)
  title TEXT NOT NULL,
  size INTEGER NOT NULL DEFAULT 0,
  seeders INTEGER,
  leechers INTEGER,
  protocol TEXT NOT NULL DEFAULT 'torrent',
  info_hash TEXT NOT NULL DEFAULT '',
  publish_date TEXT NOT NULL DEFAULT '',
  categories TEXT NOT NULL DEFAULT '',
  first_seen TEXT NOT NULL,
  last_seen TEXT NOT NULL,
  UNIQUE (indexer, guid_hash)
);
CREATE INDEX release_seen ON release(first_seen);

-- Une décision par release et par source ('mediahub', 'sonarr' ou 'radarr' pour les instantanés de comparaison).
CREATE TABLE decision (
  id INTEGER PRIMARY KEY,
  release_id INTEGER NOT NULL REFERENCES release(id) ON DELETE CASCADE,
  source TEXT NOT NULL CHECK (source IN ('mediahub','sonarr','radarr')),
  decided_at TEXT NOT NULL,
  media_id INTEGER REFERENCES media(id) ON DELETE SET NULL,
  season INTEGER,
  episodes TEXT NOT NULL DEFAULT '',  -- numéros d'épisodes séparés par des virgules
  approved INTEGER NOT NULL,
  rejections TEXT NOT NULL DEFAULT '[]',  -- JSON : [{"code":..., "message":...}]
  quality TEXT NOT NULL DEFAULT '',
  score INTEGER NOT NULL DEFAULT 0,
  formats TEXT NOT NULL DEFAULT '[]',
  languages TEXT NOT NULL DEFAULT '[]',
  UNIQUE (release_id, source, decided_at)
);
CREATE INDEX decision_release ON decision(release_id, source);

-- Requêtes envoyées à chaque indexeur, par jour (critère du plan : volume affiché).
CREATE TABLE indexer_stat (
  indexer TEXT NOT NULL,
  day TEXT NOT NULL,
  requests INTEGER NOT NULL DEFAULT 0,
  errors INTEGER NOT NULL DEFAULT 0,
  items INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (indexer, day)
);
