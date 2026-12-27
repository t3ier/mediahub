-- Durée de l'épisode (minutes) : nécessaire à la vérification de taille des releases (0 = inconnue, repli sur la série).
ALTER TABLE episode ADD COLUMN runtime INTEGER NOT NULL DEFAULT 0;
