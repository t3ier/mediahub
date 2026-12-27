-- Numérotation absolue des épisodes (animes) : nécessaire pour reconnaître « Série - 1125 » et nommer les fichiers.
ALTER TABLE episode ADD COLUMN absolute INTEGER NOT NULL DEFAULT 0;
