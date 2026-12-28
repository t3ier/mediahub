-- Dernier résultat de recherche d'un média (season et episode à 0 : tout le média, ou toute la saison).
CREATE TABLE search_result (
    media_id INTEGER NOT NULL REFERENCES media(id) ON DELETE CASCADE,
    season   INTEGER NOT NULL,
    episode  INTEGER NOT NULL,
    message  TEXT NOT NULL,
    at       TEXT NOT NULL,
    PRIMARY KEY (media_id, season, episode)
);
