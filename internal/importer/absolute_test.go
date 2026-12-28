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
