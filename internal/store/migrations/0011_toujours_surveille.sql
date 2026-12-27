-- Tout film et toute série est surveillé ; seuls les saisons et les épisodes peuvent ne plus l'être.
UPDATE media SET monitored = 1 WHERE monitored = 0;
