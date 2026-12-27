package naming

import "testing"

var testCfg = Config{ColonReplacementFormat: 4, MultiEpisodeStyle: 5, SeasonFolderFormat: "Season {season:00}", SpecialsFolderFormat: "Specials",
	StandardEpisodeFormat: "{Series TitleYear} - S{season:00}E{episode:00} - {Episode CleanTitle:90} {[Custom Formats]}{[Quality Full]}{[Mediainfo AudioCodec}{ Mediainfo AudioChannels]}{[MediaInfo VideoDynamicRangeType]}{[Mediainfo VideoCodec]}{-Release Group}",
	AnimeEpisodeFormat:    "{Series TitleYear} - S{season:00}E{episode:00} - {absolute:000} - {Episode CleanTitle:90} {[Custom Formats]}{[Quality Full]}{[Mediainfo AudioCodec}{ Mediainfo AudioChannels]}{MediaInfo AudioLanguages}{[MediaInfo VideoDynamicRangeType]}[{Mediainfo VideoCodec }{MediaInfo VideoBitDepth}bit]{-Release Group}"}

func TestBuild(t *testing.T) {
	f := File{QualityName: "WEBDL-1080p", ReleaseGroup: "GRP", Extension: ".mkv", CustomFormats: []string{"DSNP", "MULTi"},
		MediaInfo: MediaInfo{AudioCodec: "EAC3", AudioChannels: "5.1", VideoCodec: "h265"}}
	s := Series{Title: "Marvel's The Punisher", Year: 2017}
	cases := []struct {
		name string
		eps  []Episode
		f    File
		want string
	}{
		{"simple", []Episode{{Season: 1, Number: 13, Title: "Memento Mori"}}, f, "Season 01/Marvel's The Punisher (2017) - S01E13 - Memento Mori [DSNP MULTi][WEBDL-1080p][EAC3 5.1][h265]-GRP.mkv"},
		{"apostrophe et ponctuation", []Episode{{Season: 1, Number: 2, Title: "Cartman's Silly, Hate Crime: 2000?"}}, File{QualityName: "Bluray-1080p", Extension: ".mkv", MediaInfo: MediaInfo{VideoCodec: "x264"}},
			"Season 01/Marvel's The Punisher (2017) - S01E02 - Cartmans Silly Hate Crime 2000 [Bluray-1080p][x264].mkv"},
		{"plage d'épisodes (style 5)", []Episode{{Season: 1, Number: 1, Title: "Pilot (1)"}, {Season: 1, Number: 2, Title: "Pilot (2)"}, {Season: 1, Number: 3, Title: "Fin"}}, File{QualityName: "HDTV-720p", Extension: ".mkv"},
			"Season 01/Marvel's The Punisher (2017) - S01E01-E03 - Pilot + Fin [HDTV-720p].mkv"},
		{"proper et spéciaux", []Episode{{Season: 0, Number: 1, Title: "Bonus"}}, File{QualityName: "WEBDL-720p", Version: 2, Extension: ".mkv"},
			"Specials/Marvel's The Punisher (2017) - S00E01 - Bonus [WEBDL-720p Proper].mkv"},
		{"parenthèses retirées d'un seul épisode", []Episode{{Season: 6, Number: 7, Title: "Tusk (1)"}}, File{QualityName: "WEBDL-720p", Extension: ".mkv"},
			"Season 06/Marvel's The Punisher (2017) - S06E07 - Tusk 1 [WEBDL-720p].mkv"},
	}
	for _, c := range cases {
		got, err := testCfg.Build(s, c.eps, c.f)
		if err != nil || got != c.want {
			t.Errorf("%s :\n obtenu  %q (%v)\n attendu %q", c.name, got, err, c.want)
		}
	}
}

func TestAnimeAndLimits(t *testing.T) {
	s := Series{Title: "One Piece", Year: 1999, Anime: true}
	f := File{QualityName: "WEBRip-1080p", Version: 2, ReleaseGroup: "KAF", Extension: ".mkv", CustomFormats: []string{"VOSTFR"},
		MediaInfo: MediaInfo{AudioCodec: "AAC", AudioChannels: "2.0", VideoCodec: "x265", VideoBitDepth: 10, AudioLanguages: "jpn/jpn/fre"}}
	got, err := testCfg.Build(s, []Episode{{Season: 22, Number: 40, Absolute: 1125, Title: "Un titre!"}}, f)
	want := "Season 22/One Piece (1999) - S22E40 - 1125 - Un titre! [VOSTFR][WEBRip-1080p v2][AAC 2.0][JA+FR][x265 10bit]-KAF.mkv"
	if err != nil || got != want {
		t.Fatalf("anime :\n obtenu  %q (%v)\n attendu %q", got, err, want)
	}
	long := ""
	for i := 0; i < 30; i++ {
		long += "abcd "
	}
	if r := truncate(long, 90); len([]rune(r)) > 90 || r[len(r)-3:] != "…" {
		t.Errorf("troncature : %q", r)
	}
	bad := testCfg
	bad.StandardEpisodeFormat = "{Series Title} {Nimporte Quoi}"
	if _, err := bad.Build(s2(), []Episode{{Season: 1, Number: 1, Title: "x"}}, File{}); err == nil {
		t.Error("un jeton inconnu doit être une erreur, jamais ignoré")
	}
}

func s2() Series { return Series{Title: "S"} }
