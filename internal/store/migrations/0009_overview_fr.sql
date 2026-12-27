-- Résumé en français (TMDB), gardé à part du résumé importé de Sonarr/Radarr (anglais). overview_fr_at : dernière lecture.
ALTER TABLE media ADD COLUMN overview_fr TEXT NOT NULL DEFAULT '';
ALTER TABLE media ADD COLUMN overview_fr_at TEXT NOT NULL DEFAULT '';
