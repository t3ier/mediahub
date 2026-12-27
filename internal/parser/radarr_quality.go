package parser

import (
	"strings"

	"github.com/dlclark/regexp2"
)

// Port de QualityParser de Radarr 6.4.4.10685 (tag v6.4.4.10685).

// Sources de qualité Radarr (ids 0..9 : unknown, cam, telesync, telecine, workprint, dvd, tv, webdl, webrip, bluray).
const (
	RadarrSrcUnknown   = "unknown"
	RadarrSrcCam       = "cam"
	RadarrSrcTelesync  = "telesync"
	RadarrSrcTelecine  = "telecine"
	RadarrSrcWorkprint = "workprint"
	RadarrSrcDVD       = "dvd"
	RadarrSrcTV        = "tv"
	RadarrSrcWebDL     = "webdl"
	RadarrSrcWebRip    = "webrip"
	RadarrSrcBluray    = "bluray"
)

// Modifiers Radarr (ids 0..5 : none, regional, screener, rawhd, brdisk, remux).
const (
	RadarrModNone     = "none"
	RadarrModRegional = "regional"
	RadarrModScreener = "screener"
	RadarrModRawHD    = "rawhd"
	RadarrModBRDisk   = "brdisk"
	RadarrModRemux    = "remux"
)

// RadarrQuality est une qualité Radarr nommée (Quality.cs).
type RadarrQuality struct {
	Name       string
	Source     string
	Resolution int
	Modifier   string
}

func rq(name, source string, res int, mod string) RadarrQuality {
	return RadarrQuality{name, source, res, mod}
}

var (
	rqUnknown    = rq("Unknown", RadarrSrcUnknown, 0, RadarrModNone)
	rqWorkprint  = rq("WORKPRINT", RadarrSrcWorkprint, 0, RadarrModNone)
	rqCam        = rq("CAM", RadarrSrcCam, 0, RadarrModNone)
	rqTelesync   = rq("TELESYNC", RadarrSrcTelesync, 0, RadarrModNone)
	rqTelecine   = rq("TELECINE", RadarrSrcTelecine, 0, RadarrModNone)
	rqDVDSCR     = rq("DVDSCR", RadarrSrcDVD, 480, RadarrModScreener)
	rqRegional   = rq("REGIONAL", RadarrSrcDVD, 480, RadarrModRegional)
	rqSDTV       = rq("SDTV", RadarrSrcTV, 480, RadarrModNone)
	rqDVD        = rq("DVD", RadarrSrcDVD, 0, RadarrModNone)
	rqDVDR       = rq("DVD-R", RadarrSrcDVD, 480, RadarrModRemux)
	rqHDTV720    = rq("HDTV-720p", RadarrSrcTV, 720, RadarrModNone)
	rqHDTV1080   = rq("HDTV-1080p", RadarrSrcTV, 1080, RadarrModNone)
	rqHDTV2160   = rq("HDTV-2160p", RadarrSrcTV, 2160, RadarrModNone)
	rqWEBDL480   = rq("WEBDL-480p", RadarrSrcWebDL, 480, RadarrModNone)
	rqWEBDL720   = rq("WEBDL-720p", RadarrSrcWebDL, 720, RadarrModNone)
	rqWEBDL1080  = rq("WEBDL-1080p", RadarrSrcWebDL, 1080, RadarrModNone)
	rqWEBDL2160  = rq("WEBDL-2160p", RadarrSrcWebDL, 2160, RadarrModNone)
	rqBluray480  = rq("Bluray-480p", RadarrSrcBluray, 480, RadarrModNone)
	rqBluray576  = rq("Bluray-576p", RadarrSrcBluray, 576, RadarrModNone)
	rqBluray720  = rq("Bluray-720p", RadarrSrcBluray, 720, RadarrModNone)
	rqBluray1080 = rq("Bluray-1080p", RadarrSrcBluray, 1080, RadarrModNone)
	rqBluray2160 = rq("Bluray-2160p", RadarrSrcBluray, 2160, RadarrModNone)
	rqRemux1080  = rq("Remux-1080p", RadarrSrcBluray, 1080, RadarrModRemux)
	rqRemux2160  = rq("Remux-2160p", RadarrSrcBluray, 2160, RadarrModRemux)
	rqBRDisk     = rq("BR-DISK", RadarrSrcBluray, 1080, RadarrModBRDisk)
	rqRawHD      = rq("Raw-HD", RadarrSrcTV, 1080, RadarrModRawHD)
	rqWEBRip480  = rq("WEBRip-480p", RadarrSrcWebRip, 480, RadarrModNone)
	rqWEBRip720  = rq("WEBRip-720p", RadarrSrcWebRip, 720, RadarrModNone)
	rqWEBRip1080 = rq("WEBRip-1080p", RadarrSrcWebRip, 1080, RadarrModNone)
	rqWEBRip2160 = rq("WEBRip-2160p", RadarrSrcWebRip, 2160, RadarrModNone)

	rqAll = []RadarrQuality{rqUnknown, rqWorkprint, rqCam, rqTelesync, rqTelecine, rqDVDSCR, rqRegional, rqSDTV, rqDVD, rqDVDR, rqHDTV720, rqHDTV1080, rqHDTV2160, rqWEBDL480, rqWEBDL720, rqWEBDL1080, rqWEBDL2160, rqBluray480, rqBluray576, rqBluray720, rqBluray1080, rqBluray2160, rqRemux1080, rqRemux2160, rqBRDisk, rqRawHD, rqWEBRip480, rqWEBRip720, rqWEBRip1080, rqWEBRip2160}

	// Rang des sources (enum QualitySource) : sert au repli de QualityFinder.
	radarrSrcRank = map[string]int{RadarrSrcUnknown: 0, RadarrSrcCam: 1, RadarrSrcTelesync: 2, RadarrSrcTelecine: 3, RadarrSrcWorkprint: 4, RadarrSrcDVD: 5, RadarrSrcTV: 6, RadarrSrcWebDL: 7, RadarrSrcWebRip: 8, RadarrSrcBluray: 9}
)

var (
	rSourceRe = mustRe(`\b(?:
		(?<bluray>M?Blu[-_. ]?Ray|HD[-_. ]?DVD|BD(?!$)|UHD2?BD|BDISO|BDMux|BD25|BD50|BR[-_. ]?DISK)|
		(?<webdl>WEB[-_. ]?DL(?:mux)?|AmazonHD|AmazonSD|iTunesHD|MaxdomeHD|NetflixU?HD|WebHD|HBOMaxHD|DisneyHD|[. ]WEB[. ](?:[xh][ .]?26[45]|AVC|HEVC|DDP?5[. ]1)|[. ](?-i:WEB)$|(?:\d{3,4}0p)[-. ](?:Hybrid[-_. ]?)?WEB[-. ]|[-. ]WEB[-. ]\d{3,4}0p|\b\s\/\sWEB\s\/\s\b|(?:AMZN|NF|DP)[. -]WEB[. -](?!Rip))|
		(?<webrip>WebRip|Web-Rip|WEBMux)|
		(?<hdtv>HDTV)|
		(?<bdrip>BDRip|BDLight|HD[-_. ]?DVDRip|UHDBDRip)|
		(?<brrip>BRRip)|
		(?<dvdr>\d?x?M?DVD-?[R59])|
		(?<dvd>DVD(?!-R)|DVDRip|xvidvd)|
		(?<dsr>WS[-_. ]DSR|DSR)|
		(?<regional>R[0-9]{1}|REGIONAL)|
		(?<scr>SCR|SCREENER|DVDSCR|DVDSCREENER)|
		(?<ts>TS[-_. ]|TELESYNCH?|HD-TS|HDTS|PDVD|TSRip|HDTSRip)|
		(?<tc>TC|TELECINE|HD-TC|HDTC)|
		(?<cam>CAMRIP|(?:NEW)?CAM|HD-?CAM(?:Rip)?|HQCAM)|
		(?<wp>WORKPRINT|WP)|
		(?<pdtv>PDTV)|
		(?<sdtv>SDTV)|
		(?<tvrip>TVRip)
		)(?:\b|$|[ .])`, ic|regexp2.IgnorePatternWhitespace)
	rRawHDRe       = mustRe(`\b(?<rawhd>RawHD|Raw[-_. ]HD)\b`, ic)
	rMpeg2Re       = mustRe(`\b(?<mpeg2>MPEG[-_. ]?2)\b`, 0)
	rBRDiskRe      = mustRe(`^(?!.*\b((?<!HD[._ -]|HD)DVD|BDRip|720p|MKV|XviD|WMV|d3g|(BD)?REMUX|^(?=.*1080p)(?=.*HEVC)|[xh][-_. ]?26[45]|German.*[DM]L|((?<=\d{4}).*German.*([DM]L)?)(?=.*\b(AVC|HEVC|VC[-_. ]?1|MVC|MPEG[-_. ]?2)\b))\b)(((?=.*\b(Blu[-_. ]?ray|BD|HD[-_. ]?DVD)\b)(?=.*\b(AVC|HEVC|VC[-_. ]?1|MVC|MPEG[-_. ]?2|BDMV|ISO)\b))|^((?=.*\b(((?=.*\b((.*_)?COMPLETE.*|Dis[ck])\b)(?=.*(Blu[-_. ]?ray|HD[-_. ]?DVD)))|3D[-_. ]?BD|BR[-_. ]?DISK|Full[-_. ]?Blu[-_. ]?ray|^((?=.*((BD|UHD)[-_. ]?(25|50|66|100|ISO)))))))).*`, ic)
	rResolutionRe  = mustRe(`\b(?:(?<R360p>360p)|(?<R480p>480p|480i|640x480|848x480)|(?<R540p>540p)|(?<R576p>576p)|(?<R720p>720p|1280x720|960p)|(?<R1080p>1080p|1920x1080|1440p|FHD|1080i|4kto1080p)|(?<R2160p>2160p|3840x2160|4k[-_. ](?:UHD|HEVC|BD|H\.?265)|(?:UHD|HEVC|BD|H\.?265)[-_. ]4k))\b`, ic)
	rAltResolution = mustRe(`\b(?<R2160p>UHD)\b|(?<R2160p>\[4K\])`, ic)
	rCodecRe       = mustRe(`\b(?:(?<x264>x264)|(?<h264>h264)|(?<xvidhd>XvidHD)|(?<xvid>X-?vid)|(?<divx>divx))\b`, ic)
	rOtherSource   = mustRe(`(?<hdtv>HD[-_. ]TV)|(?<sdtv>SD[-_. ]TV)`, ic)
	rAnimeBluray   = mustRe(`bd(?:720|1080|2160)|(?<=[-_. (\[])bd(?=[-_. )\]])`, ic)
	rAnimeWebDL    = mustRe(`\[WEB\]|[\[\(]WEB[ .]`, ic)
	rHighDefPdtv   = mustRe(`hr[-_. ]ws`, ic)
	rRemuxRe       = mustRe(`(?:[_. \[]|\d{4}p-|\bHybrid-)(?<remux>(?:(BD|UHD)[-_. ]?)?Remux)\b|(?<remux>(?:(BD|UHD)[-_. ]?)?Remux[_. ]\d{4}p)`, ic)
	rGermanRemuxRe = mustRe(`((?<=\d{4}).*German.*([DM]L)?)(?=.*\b(AVC|HEVC|VC[_. -]?1|MVC|MPEG[_. -]?2))(?=.*Blu-?ray)`, ic)
)

func rParseResolution(name string) int {
	m, _ := rResolutionRe.FindStringMatch(name)
	alt, _ := rAltResolution.FindStringMatch(name)
	if m == nil && alt == nil {
		return 0
	}
	if m != nil {
		for _, r := range []struct {
			g   string
			res int
		}{{"R360p", 360}, {"R480p", 480}, {"R540p", 540}, {"R576p", 576}, {"R720p", 720}, {"R1080p", 1080}} {
			if groupOK(m, r.g) {
				return r.res
			}
		}
		if groupOK(m, "R2160p") {
			return 2160
		}
	}
	if alt != nil && groupOK(alt, "R2160p") {
		return 2160
	}
	return 0
}

// rFindBySourceAndResolution reproduit QualityFinder.FindBySourceAndResolution de Radarr.
func rFindBySourceAndResolution(source string, res int, mod string) RadarrQuality {
	for _, q := range rqAll {
		if q.Source == source && q.Resolution == res && q.Modifier == mod {
			return q
		}
	}
	var unk []RadarrQuality
	for _, q := range rqAll {
		if q.Source == source && q.Resolution == 0 && q.Modifier == mod && q != rqUnknown {
			unk = append(unk, q)
		}
	}
	if len(unk) == 1 {
		return unk[0]
	}
	for _, q := range unk {
		if radarrSrcRank[q.Source] >= radarrSrcRank[source] {
			return q
		}
	}
	// Repli : même modifier et même résolution, source la plus proche (ordre croissant des sources).
	best := rqUnknown
	bestRank := 1 << 30
	for _, q := range rqAll {
		r := radarrSrcRank[q.Source]
		if q.Modifier == mod && q.Resolution == res && r >= radarrSrcRank[source] && r < bestRank {
			best, bestRank = q, r
		}
	}
	return best
}

// ParseRadarrQuality reproduit QualityParser.ParseQuality (sans repli sur l'extension de fichier).
func ParseRadarrQuality(name string) RadarrQuality {
	name = strings.TrimSpace(name)
	if name == "" {
		return rqUnknown
	}
	return rParseQualityName(name)
}

func rParseQualityName(name string) RadarrQuality {
	normalized := strings.TrimSpace(strings.ReplaceAll(name, "_", " "))
	var sourceMatch *regexp2.Match
	for m, _ := rSourceRe.FindStringMatch(normalized); m != nil; m, _ = rSourceRe.FindNextMatch(m) {
		sourceMatch = m
	}
	resolution := rParseResolution(normalized)
	codec, _ := rCodecRe.FindStringMatch(normalized)
	hasCodec := func(g string) bool { return codec != nil && groupOK(codec, g) }
	remux := matched(rRemuxRe, normalized) || matched(rGermanRemuxRe, normalized)
	brDisk := matched(rBRDiskRe, normalized)

	if matched(rRawHDRe, normalized) && !brDisk {
		return rqRawHD
	}

	if sourceMatch != nil {
		src := func(g string) bool { return groupOK(sourceMatch, g) }
		switch {
		case src("bluray"):
			switch {
			case brDisk:
				return rqBRDisk
			case hasCodec("xvid") || hasCodec("divx"):
				return rqBluray480
			case resolution == 2160:
				return pickR(remux, rqRemux2160, rqBluray2160)
			case resolution == 1080:
				return pickR(remux, rqRemux1080, rqBluray1080)
			case resolution == 720:
				return rqBluray720
			case resolution == 576:
				return rqBluray576
			case resolution == 360 || resolution == 480 || resolution == 540:
				return rqBluray480
			case remux && resolution != 720:
				return rqRemux1080
			}
			return rqBluray720
		case src("webdl"):
			switch {
			case resolution == 2160:
				return rqWEBDL2160
			case resolution == 1080:
				return rqWEBDL1080
			case resolution == 720:
				return rqWEBDL720
			case strings.Contains(name, "[WEBDL]"):
				return rqWEBDL720
			}
			return rqWEBDL480
		case src("webrip"):
			switch resolution {
			case 2160:
				return rqWEBRip2160
			case 1080:
				return rqWEBRip1080
			case 720:
				return rqWEBRip720
			}
			return rqWEBRip480
		case src("scr"):
			return rqDVDSCR
		case src("cam"):
			return rqCam
		case src("ts"):
			q := rqTelesync
			q.Resolution = resolution // Radarr affecte la résolution détectée à TELESYNC
			return q
		case src("tc"):
			return rqTelecine
		case src("wp"):
			return rqWorkprint
		case src("regional"):
			return rqRegional
		case src("hdtv"):
			switch {
			case matched(rMpeg2Re, normalized):
				return rqRawHD
			case resolution == 2160:
				return rqHDTV2160
			case resolution == 1080:
				return rqHDTV1080
			case resolution == 720:
				return rqHDTV720
			case strings.Contains(name, "[HDTV]"):
				return rqHDTV720
			}
			return rqSDTV
		case src("bdrip") || src("brrip"):
			switch resolution {
			case 720:
				return rqBluray720
			case 1080:
				return rqBluray1080
			case 2160:
				return rqBluray2160
			case 576:
				return rqBluray576
			}
			return rqBluray480
		case src("dvdr"):
			return rqDVDR
		case src("dvd"):
			return rqDVD
		case src("pdtv") || src("sdtv") || src("dsr") || src("tvrip"):
			switch {
			case resolution == 1080 || containsFold(normalized, "1080p"):
				return rqHDTV1080
			case resolution == 720 || containsFold(normalized, "720p"):
				return rqHDTV720
			case matched(rHighDefPdtv, normalized):
				return rqHDTV720
			}
			return rqSDTV
		}
	}

	if sourceMatch == nil && remux && resolution != 0 {
		switch resolution {
		case 480:
			return rqBluray480
		case 720:
			return rqBluray720
		case 2160:
			return rqRemux2160
		case 1080:
			return rqRemux1080
		}
	}

	if matched(rAnimeBluray, normalized) {
		switch {
		case resolution == 360 || resolution == 480 || resolution == 540 || resolution == 576 || containsFold(normalized, "480p"):
			return rqDVD
		case resolution == 1080 || containsFold(normalized, "1080p"):
			return pickR(remux, rqRemux1080, rqBluray1080)
		case resolution == 2160 || containsFold(normalized, "2160p"):
			return pickR(remux, rqRemux2160, rqBluray2160)
		case remux && resolution != 720:
			return rqRemux1080
		}
		return rqBluray720
	}

	if matched(rAnimeWebDL, normalized) {
		switch {
		case resolution == 360 || resolution == 480 || resolution == 540 || resolution == 576 || containsFold(normalized, "480p"):
			return rqWEBDL480
		case resolution == 1080 || containsFold(normalized, "1080p"):
			return rqWEBDL1080
		case resolution == 2160 || containsFold(normalized, "2160p"):
			return rqWEBDL2160
		}
		return rqWEBDL720
	}

	if resolution != 0 {
		// (la source par extension de fichier n'est pas reproduite : les titres de release n'en ont pas)
		source, mod := RadarrSrcUnknown, RadarrModNone
		if remux {
			source, mod = RadarrSrcBluray, RadarrModRemux
		}
		unknownSrc := source == RadarrSrcUnknown
		switch resolution {
		case 2160:
			if unknownSrc {
				return rqHDTV2160
			}
			return rFindBySourceAndResolution(source, 2160, mod)
		case 1080:
			if unknownSrc {
				return rqHDTV1080
			}
			return rFindBySourceAndResolution(source, 1080, mod)
		case 720:
			if unknownSrc {
				return rqHDTV720
			}
			return rFindBySourceAndResolution(source, 720, mod)
		case 360, 480, 540, 576:
			if unknownSrc {
				return rqSDTV
			}
			return rFindBySourceAndResolution(source, 480, mod)
		}
	}

	if hasCodec("x264") {
		return rqSDTV
	}
	if containsFold(normalized, "848x480") {
		switch {
		case strings.Contains(normalized, "dvd"):
			return rqDVD
		case containsFold(normalized, "bluray"):
			return rqBluray480
		}
		return rqSDTV
	}
	if containsFold(normalized, "1280x720") {
		return pickR(containsFold(normalized, "bluray"), rqBluray720, rqHDTV720)
	}
	if containsFold(normalized, "1920x1080") {
		return pickR(containsFold(normalized, "bluray"), rqBluray1080, rqHDTV1080)
	}
	for _, c := range []struct {
		s string
		q RadarrQuality
	}{{"bluray720p", rqBluray720}, {"bluray1080p", rqBluray1080}, {"bluray2160p", rqBluray2160}} {
		if containsFold(normalized, c.s) {
			return c.q
		}
	}
	if m, _ := rOtherSource.FindStringMatch(normalized); m != nil {
		if groupOK(m, "sdtv") {
			return rqSDTV
		}
		if groupOK(m, "hdtv") {
			return rqHDTV720
		}
	}
	return rqUnknown
}

func pickR(cond bool, a, b RadarrQuality) RadarrQuality {
	if cond {
		return a
	}
	return b
}
