-- Pack de plusieurs saisons : saisons couvertes, en JSON (« [1,2,3] »). Vide pour tout autre téléchargement.
ALTER TABLE download ADD COLUMN seasons TEXT NOT NULL DEFAULT '';
