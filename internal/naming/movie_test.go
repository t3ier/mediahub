package naming

import (
	"strings"
	"testing"
)

func TestBuildMovie(t *testing.T) {
	c := Config{ColonReplacementFormat: ColonFormat("smart"), ReplaceIllegalCharacters: true}
	m := Movie{Title: "Dune: Deuxième partie", Year: 2024, TmdbID: 693134}
	f := File{QualityName: "Bluray-1080p", ReleaseGroup: "GRP", Extension: ".mkv", MediaInfo: MediaInfo{VideoCodec: "x265"}}
	for format, want := range map[string]string{
		DefaultMovieFormat: "Dune Deuxième partie (2024) Bluray-1080p.mkv",
		"{Movie CleanTitle} ({Release Year}) [{Quality Full}][{MediaInfo VideoCodec}]{-Release Group}": "Dune Deuxième partie (2024) [Bluray-1080p][x265]-GRP.mkv",
		"{Movie Title} {Edition Tags} {tmdbid}":                                                        "Dune Deuxième partie 693134.mkv",
	} {
		got, err := c.BuildMovie(format, m, f)
		if err != nil || got != want {
			t.Errorf("%q : %q, %v ; attendu %q", format, got, err, want)
		}
	}
	if _, err := c.BuildMovie("{Movie Title} {Jeton Inconnu}", m, f); err == nil {
		t.Error("un jeton inconnu doit être refusé")
	}
	if got := titleThe("The Matrix"); got != "Matrix, The" {
		t.Errorf("titleThe : %q", got)
	}
}

// Format réel de Radarr (guides TRaSH) : identifiant entre accolades, édition vide retirée, jeton 3D.
func TestBuildMovieRadarrFormat(t *testing.T) {
	c := Config{ColonReplacementFormat: ColonFormat("smart"), ReplaceIllegalCharacters: true}
	format := "{Movie CleanTitle} {(Release Year)} {tmdb-{TmdbId}} - {edition-{Edition Tags}} {[MediaInfo 3D]}{[Custom Formats]}{[Quality Full]}{[Mediainfo AudioCodec}{ Mediainfo AudioChannels]}{[MediaInfo VideoDynamicRangeType]}{[Mediainfo VideoCodec]}{-Release Group}"
	m := Movie{Title: "Avatar", Year: 2009, TmdbID: 19995}
	f := File{QualityName: "Bluray-1080p", Version: 1, ReleaseGroup: "GRP", Extension: ".mkv", SceneName: "Avatar.2009.3D.HSBS.1080p.BluRay-GRP", MediaInfo: MediaInfo{AudioCodec: "DTS", AudioChannels: "5.1", VideoCodec: "x264"}}
	got, err := c.BuildMovie(format, m, f)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Avatar (2009) {tmdb-19995} [3D][Bluray-1080p][DTS 5.1][x264]-GRP.mkv"; got != want {
		t.Fatalf("\n reçu    %q\n attendu %q", got, want)
	}
	f.SceneName = "Avatar.2009.1080p.BluRay-GRP"
	if got, _ := c.BuildMovie(format, m, f); strings.Contains(got, "3D") || strings.Contains(got, "edition") {
		t.Fatalf("ni 3D ni édition attendus : %q", got)
	}
}
