-- téléchargement choisi à la main dans la recherche : il ne remplace jamais un fichier mieux noté sans confirmation
ALTER TABLE download ADD COLUMN manual INTEGER NOT NULL DEFAULT 0;
