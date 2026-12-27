-- Recherche d'une saison : un épisode isolé mieux noté que le pack de saison est téléchargé en plus du pack.
-- after_id désigne le téléchargement du pack : l'épisode n'est importé qu'une fois le pack importé (il le remplace).
ALTER TABLE download ADD COLUMN after_id INTEGER NOT NULL DEFAULT 0;
