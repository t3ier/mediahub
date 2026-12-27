-- mediahub gère seul toute la bibliothèque : la colonne « propriétaire » (sonarr, radarr ou mediahub) n'a plus de sens.
ALTER TABLE media DROP COLUMN owner;
