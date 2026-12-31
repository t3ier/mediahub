package importer

import "testing"

// « S01E1156 » d'un anime long est le numéro absolu 1156, rangé en saison 23.
func TestIdentifyAbsoluAnnonceSaisonUn(t *testing.T) {
	in := EpisodeInput{
		Known: func(s, n int) (EpisodeRef, bool) {
			return EpisodeRef{Season: s, Number: n}, s == 1 && n <= 61 || s == 23 && n >= 1156
		},
		KnownAbs: func(a int) (EpisodeRef, bool) { return EpisodeRef{Season: 23, Number: a, Absolute: a}, a >= 1156 },
	}
	in.Series.Anime = true
	for name, want := range map[string][2]int{
		"One Piece S01E1156 VOSTFR 1080p WEB x264.mkv": {23, 1156},
		"One Piece EP1174 SUBFRENCH 1080p.mkv":         {23, 1174},
		"One Piece S01E05 VOSTFR.mkv":                  {1, 5},
	} {
		s, n, err := Identify(in, name)
		if err != nil || s != want[0] || len(n) != 1 || n[0] != want[1] {
			t.Errorf("%s : S%d %v %v", name, s, n, err)
		}
	}
}

// « Titre.175.mkv » d'un anime : un numéro absolu écrit sans marque de saison, que l'analyseur lit « saison 1,
// épisode 75 ». Il ne doit pas retomber sur l'épisode absolu 75 (deux fichiers pour un même épisode : quarantaine).
func TestIdentifyAbsoluCompact(t *testing.T) {
	// saison 1 : 1 à 39 ; saison 3 : absolus 75 à 107 ; saison 5 : absolus 140 à 194 (numéros d'épisode repris à 1)
	abs := func(a int) (EpisodeRef, bool) {
		switch {
		case a >= 1 && a <= 39:
			return EpisodeRef{Season: 1, Number: a, Absolute: a}, true
		case a >= 75 && a <= 107:
			return EpisodeRef{Season: 3, Number: a - 74, Absolute: a}, true
		case a >= 140 && a <= 194:
			return EpisodeRef{Season: 5, Number: a - 139, Absolute: a}, true
		}
		return EpisodeRef{}, false
	}
	in := EpisodeInput{
		Known: func(s, n int) (EpisodeRef, bool) {
			return EpisodeRef{Season: s, Number: n}, s == 1 && n >= 1 && n <= 39 || s == 3 && n >= 1 && n <= 33 || s == 5 && n >= 1 && n <= 55
		},
		KnownAbs: abs,
	}
	in.Series.Anime = true
	for name, want := range map[string][2]int{
		"Mon.Anime.175.Les vingt dernieres minutes.mkv": {5, 36},
		"Mon.Anime.075.La formule magique.mkv":          {3, 1},
		"Mon.Anime.105.Un titre.mkv":                    {3, 31}, // l'épisode 5 de la saison 1 existe : l'absolu l'emporte
		"Mon.Anime.S01E05.Un titre.mkv":                 {1, 5},
		"Mon.Anime.1x05.Un titre.mkv":                   {1, 5},
	} {
		s, n, err := Identify(in, name)
		if err != nil || s != want[0] || len(n) != 1 || n[0] != want[1] {
			t.Errorf("%s : S%d %v %v", name, s, n, err)
		}
	}
	// série ordinaire : « 105 » reste la saison 1, épisode 5
	in.Series.Anime = false
	if s, n, err := Identify(in, "Ma.Serie.105.Un titre.mkv"); err != nil || s != 1 || len(n) != 1 || n[0] != 5 {
		t.Errorf("série ordinaire : S%d %v %v", s, n, err)
	}
}
