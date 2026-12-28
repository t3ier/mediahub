package importer

import "testing"

// « S3 - 01 » (fansubs) est la saison 3, épisode 1, pas le numéro absolu 1.
func TestIdentifySaisonTiret(t *testing.T) {
	in := EpisodeInput{Known: func(s, n int) (EpisodeRef, bool) { return EpisodeRef{Season: s, Number: n}, s <= 3 }}
	in.Series.Anime = true
	s, n, err := Identify(in, "[sekkusu&ok] Tokyo Ghoul RE S3 - 01 VOSTFR-VF [Multi-Audio] [1080p].mkv")
	if err != nil || s != 3 || len(n) != 1 || n[0] != 1 {
		t.Fatalf("S%d %v %v", s, n, err)
	}
}
