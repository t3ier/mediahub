-- Rôle des comptes : « admin » (tous les droits) ou « membre » (ajout et recherche automatique, le reste en lecture).
ALTER TABLE user ADD COLUMN role TEXT NOT NULL DEFAULT 'admin';
