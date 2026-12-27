-- Bibliothèque importée de Sonarr/Radarr (M1). `raw` garde le JSON d'origine pour ne rien perdre.
CREATE TABLE media (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('series','movie')),
  owner TEXT NOT NULL CHECK (owner IN ('sonarr','radarr','mediahub')),
  src_id INTEGER NOT NULL,
  title TEXT NOT NULL,
  sort_title TEXT NOT NULL,
  year INTEGER,
  tmdb_id INTEGER,
  tvdb_id INTEGER,
  imdb_id TEXT,
  path TEXT NOT NULL,
  root_folder TEXT NOT NULL DEFAULT '',
  monitored INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT '',
  series_type TEXT NOT NULL DEFAULT '',
  quality_profile_id INTEGER,
  size_on_disk INTEGER NOT NULL DEFAULT 0,
  added_at TEXT NOT NULL DEFAULT '',
  overview TEXT NOT NULL DEFAULT '',
  raw TEXT NOT NULL,
  UNIQUE (kind, src_id)
);
CREATE INDEX media_sort ON media(kind, sort_title);

CREATE TABLE media_file (
  id INTEGER PRIMARY KEY,
  media_id INTEGER NOT NULL REFERENCES media(id) ON DELETE CASCADE,
  src_id INTEGER NOT NULL,
  relative_path TEXT NOT NULL,
  size INTEGER NOT NULL DEFAULT 0,
  quality TEXT NOT NULL DEFAULT '',
  release_group TEXT NOT NULL DEFAULT '',
  scene_name TEXT NOT NULL DEFAULT '',
  custom_format_score INTEGER NOT NULL DEFAULT 0,
  languages TEXT NOT NULL DEFAULT '',
  media_info TEXT NOT NULL DEFAULT '',
  added_at TEXT NOT NULL DEFAULT '',
  raw TEXT NOT NULL,
  UNIQUE (media_id, src_id)
);

CREATE TABLE episode (
  id INTEGER PRIMARY KEY,
  media_id INTEGER NOT NULL REFERENCES media(id) ON DELETE CASCADE,
  src_id INTEGER NOT NULL,
  season INTEGER NOT NULL,
  number INTEGER NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  air_date TEXT NOT NULL DEFAULT '',
  monitored INTEGER NOT NULL DEFAULT 0,
  file_src_id INTEGER NOT NULL DEFAULT 0,
  tvdb_id INTEGER,
  UNIQUE (media_id, src_id)
);
CREATE INDEX episode_media ON episode(media_id, season, number);

CREATE TABLE quality_profile (
  id INTEGER PRIMARY KEY,
  app TEXT NOT NULL,
  src_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  cutoff INTEGER NOT NULL DEFAULT 0,
  cutoff_format_score INTEGER NOT NULL DEFAULT 0,
  min_format_score INTEGER NOT NULL DEFAULT 0,
  min_upgrade_format_score INTEGER NOT NULL DEFAULT 0,
  upgrade_allowed INTEGER NOT NULL DEFAULT 0,
  raw TEXT NOT NULL,
  UNIQUE (app, src_id)
);

CREATE TABLE custom_format (
  id INTEGER PRIMARY KEY,
  app TEXT NOT NULL,
  src_id INTEGER NOT NULL,
  name TEXT NOT NULL,
  raw TEXT NOT NULL,
  UNIQUE (app, src_id)
);

-- Réglages globaux importés tels quels (nommage, gestion des médias, indexeurs, dossiers racine...).
CREATE TABLE arr_config (
  app TEXT NOT NULL,
  name TEXT NOT NULL,
  json TEXT NOT NULL,
  PRIMARY KEY (app, name)
);
