-- Page de la release chez l’indexeur (sans clé), pour le lien de la file d’attente. Vide pour les anciens téléchargements.
ALTER TABLE download ADD COLUMN info_url TEXT NOT NULL DEFAULT '';
