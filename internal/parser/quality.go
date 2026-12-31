// Package parser extrait d'un titre de release la qualité, le groupe et les langues.
//
// Port du comportement de Sonarr (QualityParser, ReleaseGroupParser, LanguageParser), validé
// contre l'API /parse de l'instance de référence (voir internal/parser/oracle_test.go).
package parser

import (
	"strings"
	"time"

	"github.com/dlclark/regexp2"
)

// Timeout appliqué à chaque correspondance de regex : un garde-fou contre un motif qui ne finirait pas, pas une
// mesure. À 250 ms il expirait parfois quand le serveur était chargé, et la qualité était alors lue de travers sans
// erreur (du 1080p pris pour du 480p).
const Timeout = 3 * time.Second

func mustRe(pattern string, opts regexp2.RegexOptions) *regexp2.Regexp {
	re := regexp2.MustCompile(pattern, opts)
	re.MatchTimeout = Timeout
	return re
}

const ic = regexp2.IgnoreCase

// Sources de qualité (noms de l'API Sonarr).
const (
	SrcUnknown       = "unknown"
	SrcTelevision    = "television"
	SrcTelevisionRaw = "televisionRaw"
	SrcWeb           = "web"
	SrcWebRip        = "webRip"
	SrcDVD           = "dvd"
	SrcBluray        = "bluray"
	SrcBlurayRaw     = "blurayRaw"
)

// Quality est une qualité nommée avec sa source et sa résolution.
type Quality struct {
	Name       string
	Source     string
	Resolution int
}

var (
	qUnknown      = Quality{"Unknown", SrcUnknown, 0}
	qSDTV         = Quality{"SDTV", SrcTelevision, 480}
	qDVD          = Quality{"DVD", SrcDVD, 480}
	qWEBDL480     = Quality{"WEBDL-480p", SrcWeb, 480}
	qWEBRip480    = Quality{"WEBRip-480p", SrcWebRip, 480}
	qBluray480    = Quality{"Bluray-480p", SrcBluray, 480}
	qBluray576    = Quality{"Bluray-576p", SrcBluray, 576}
	qHDTV720      = Quality{"HDTV-720p", SrcTelevision, 720}
	qWEBDL720     = Quality{"WEBDL-720p", SrcWeb, 720}
	qWEBRip720    = Quality{"WEBRip-720p", SrcWebRip, 720}
	qBluray720    = Quality{"Bluray-720p", SrcBluray, 720}
	qHDTV1080     = Quality{"HDTV-1080p", SrcTelevision, 1080}
	qWEBDL1080    = Quality{"WEBDL-1080p", SrcWeb, 1080}
	qWEBRip1080   = Quality{"WEBRip-1080p", SrcWebRip, 1080}
	qBluray1080   = Quality{"Bluray-1080p", SrcBluray, 1080}
	qRemux1080    = Quality{"Bluray-1080p Remux", SrcBlurayRaw, 1080}
	qHDTV2160     = Quality{"HDTV-2160p", SrcTelevision, 2160}
	qWEBDL2160    = Quality{"WEBDL-2160p", SrcWeb, 2160}
	qWEBRip2160   = Quality{"WEBRip-2160p", SrcWebRip, 2160}
	qBluray2160   = Quality{"Bluray-2160p", SrcBluray, 2160}
	qRemux2160    = Quality{"Bluray-2160p Remux", SrcBlurayRaw, 2160}
	qRawHD        = Quality{"Raw-HD", SrcTelevisionRaw, 1080}
	allQualities  = []Quality{qSDTV, qDVD, qWEBDL480, qWEBRip480, qBluray480, qBluray576, qHDTV720, qWEBDL720, qWEBRip720, qBluray720, qHDTV1080, qWEBDL1080, qWEBRip1080, qBluray1080, qRemux1080, qHDTV2160, qWEBDL2160, qWEBRip2160, qBluray2160, qRemux2160, qRawHD}
	sourceRegex   = mustRe(`\b(?:(?<bluray>BluRay|Blu-Ray|HD-?DVD|BDMux|BD(?!$))|(?<webdl>WEB[-_. ]DL(?:mux)?|WEBDL|AmazonHD|AmazonSD|iTunesHD|MaxdomeHD|NetflixU?HD|WebHD|HBOMaxHD|DisneyHD|[. ]WEB[. ](?:[xh][ .]?26[456]|AVC|HEVC|EAC3|DDP?[ .]?5[. ]1)|[. ](?-i:WEB)$|(?:720|1080|2160)p[-. ]WEB[-. ]|[-. ]WEB[-. ](?:720|1080|2160)p|\b\s\/\sWEB\s\/\s\b|(?:AMZN|ATVP|DP|NF)[. -]WEB[. -](?!Rip))|(?<webrip>WebRip|Web-Rip|WEBMux)|(?<hdtv>HDTV)|(?<bdrip>BDRip|BDLight)|(?<brrip>BRRip)|(?<dvd>DVD|DVDRip|NTSC|PAL|xvidvd)|(?<dsr>WS[-_. ]DSR|DSR)|(?<pdtv>PDTV)|(?<sdtv>SDTV)|(?<tvrip>TVRip))(?:\b|$|[ .])`, ic)
	rawHDRegex    = mustRe(`\b(?<rawhd>RawHD|Raw[-_. ]HD)\b`, ic)
	mpeg2Regex    = mustRe(`\b(?<mpeg2>MPEG[-_. ]?2)\b`, 0)
	resolutionRe  = mustRe(`\b(?:(?<R360p>360p)|(?<R480p>480p|480i|640x480|848x480)|(?<R540p>540p)|(?<R576p>576p)|(?<R720p>720p|1280x720|960p)|(?<R1080p>1080p|1920x1080|1440p|FHD|1080i|4kto1080p)|(?<R2160p>2160p|3840x2160|4k[-_. ](?:UHD|HEVC|BD|H26[56])|(?:UHD|HEVC|BD|H26[56])[-_. ]4k))\b`, ic)
	altResolution = mustRe(`\b(?<R2160p>UHD)\b|(?<R2160p>\[4K\])`, ic)
	codecRegex    = mustRe(`\b(?:(?<x264>x264)|(?<h264>h264)|(?<xvidhd>XvidHD)|(?<xvid>Xvid)|(?<divx>divx))\b`, ic)
	otherSource   = mustRe(`(?<hdtv>HD[-_. ]TV)|(?<sdtv>SD[-_. ]TV)`, ic)
	animeBluray   = mustRe(`bd(?:720|1080|2160)|(?<=[-_. (\[])bd(?=[-_. )\]])`, ic)
	animeWebDL    = mustRe(`\[WEB\]|[\[\(]WEB[ .]`, ic)
	highDefPdtv   = mustRe(`hr[-_. ]ws`, ic)
	remuxRegex    = mustRe(`(?:[_. ]|\d{4}p-|\bHybrid-)(?<remux>(?:(BD|UHD)[-_. ]?)?Remux)\b|(?<remux>(?:(BD|UHD)[-_. ]?)?Remux[_. ]\d{4}p)`, ic)
)

func matched(re *regexp2.Regexp, s string) bool {
	ok, err := re.MatchString(s)
	return err == nil && ok
}

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

func groupOK(m *regexp2.Match, name string) bool {
	g := m.GroupByName(name)
	return g != nil && len(g.Captures) > 0
}

func parseResolution(name string) int {
	m, _ := resolutionRe.FindStringMatch(name)
	alt, _ := altResolution.FindStringMatch(name)
	if m == nil && alt == nil {
		return 0
	}
	if m != nil {
		for _, r := range []struct {
			g   string
			res int
		}{{"R360p", 360}, {"R480p", 480}, {"R540p", 540}, {"R576p", 576}, {"R720p", 720}, {"R1080p", 1080}, {"R2160p", 2160}} {
			if groupOK(m, r.g) {
				return r.res
			}
		}
	}
	if alt != nil && groupOK(alt, "R2160p") {
		return 2160
	}
	return 0
}

// findBySourceAndResolution reproduit QualityFinder.FindBySourceAndResolution.
func findBySourceAndResolution(source string, res int) Quality {
	for _, q := range allQualities {
		if q.Source == source && q.Resolution == res {
			return q
		}
	}
	return qUnknown
}

// ParseQuality renvoie la qualité déduite du nom de release.
func ParseQuality(name string) Quality {
	name = strings.TrimSpace(name)
	if name == "" {
		return qUnknown
	}
	normalized := strings.TrimSpace(strings.ReplaceAll(name, "_", " "))
	if matched(rawHDRegex, normalized) {
		return qRawHD
	}
	var sourceMatch *regexp2.Match
	for m, _ := sourceRegex.FindStringMatch(normalized); m != nil; m, _ = sourceRegex.FindNextMatch(m) {
		sourceMatch = m
	}
	resolution := parseResolution(normalized)
	codec, _ := codecRegex.FindStringMatch(normalized)
	hasCodec := func(g string) bool { return codec != nil && groupOK(codec, g) }
	remux := matched(remuxRegex, normalized)

	if sourceMatch != nil {
		src := func(g string) bool { return groupOK(sourceMatch, g) }
		switch {
		case src("bluray"):
			switch {
			case hasCodec("xvid") || hasCodec("divx"):
				return qBluray480
			case resolution == 2160:
				return pick(remux, qRemux2160, qBluray2160)
			case resolution == 1080:
				return pick(remux, qRemux1080, qBluray1080)
			case resolution == 576:
				return qBluray576
			case resolution == 360 || resolution == 480 || resolution == 540:
				return qBluray480
			case remux && resolution != 720:
				return qRemux1080
			}
			return qBluray720
		case src("webdl"):
			switch {
			case resolution == 2160:
				return qWEBDL2160
			case resolution == 1080:
				return qWEBDL1080
			case resolution == 720:
				return qWEBDL720
			case strings.Contains(name, "[WEBDL]"):
				return qWEBDL720
			}
			return qWEBDL480
		case src("webrip"):
			switch resolution {
			case 2160:
				return qWEBRip2160
			case 1080:
				return qWEBRip1080
			case 720:
				return qWEBRip720
			}
			return qWEBRip480
		case src("hdtv"):
			switch {
			case matched(mpeg2Regex, normalized):
				return qRawHD
			case resolution == 2160:
				return qHDTV2160
			case resolution == 1080:
				return qHDTV1080
			case resolution == 720:
				return qHDTV720
			case strings.Contains(name, "[HDTV]"):
				return qHDTV720
			}
			return qSDTV
		case src("bdrip") || src("brrip"):
			switch resolution {
			case 720:
				return qBluray720
			case 1080:
				return qBluray1080
			case 2160:
				return qBluray2160
			}
			return qBluray480
		case src("dvd"):
			return qDVD
		case src("pdtv") || src("sdtv") || src("dsr") || src("tvrip"):
			switch {
			case resolution == 1080 || containsFold(normalized, "1080p"):
				return qHDTV1080
			case resolution == 720 || containsFold(normalized, "720p"):
				return qHDTV720
			case matched(highDefPdtv, normalized):
				return qHDTV720
			}
			return qSDTV
		}
	}

	if sourceMatch == nil && remux && resolution != 0 {
		switch resolution {
		case 480:
			return qBluray480
		case 720:
			return qBluray720
		case 2160:
			return qRemux2160
		case 1080:
			return qRemux1080
		}
	}

	if matched(animeBluray, normalized) {
		switch {
		case resolution == 360 || resolution == 480 || resolution == 540 || resolution == 576 || containsFold(normalized, "480p"):
			return qDVD
		case resolution == 1080 || containsFold(normalized, "1080p"):
			return pick(remux, qRemux1080, qBluray1080)
		case resolution == 2160 || containsFold(normalized, "2160p"):
			return pick(remux, qRemux2160, qBluray2160)
		case remux && resolution != 720:
			return qRemux1080
		}
		return qBluray720
	}

	if matched(animeWebDL, normalized) {
		switch {
		case resolution == 360 || resolution == 480 || resolution == 540 || resolution == 576 || containsFold(normalized, "480p"):
			return qWEBDL480
		case resolution == 1080 || containsFold(normalized, "1080p"):
			return qWEBDL1080
		case resolution == 2160 || containsFold(normalized, "2160p"):
			return qWEBDL2160
		}
		return qWEBDL720
	}

	if resolution != 0 {
		source := SrcUnknown
		if remux {
			source = SrcBlurayRaw
		}
		// (la source par extension de fichier n'est pas reproduite : les titres de release n'en ont pas)
		switch resolution {
		case 2160:
			if source == SrcUnknown {
				return qHDTV2160
			}
			return findBySourceAndResolution(source, 2160)
		case 1080:
			if source == SrcUnknown {
				return qHDTV1080
			}
			return findBySourceAndResolution(source, 1080)
		case 720:
			if source == SrcUnknown {
				return qHDTV720
			}
			return findBySourceAndResolution(source, 720)
		case 360, 480, 540, 576:
			if source == SrcUnknown {
				return qSDTV
			}
			return findBySourceAndResolution(source, 480)
		}
	}

	if hasCodec("x264") {
		return qSDTV
	}
	if strings.Contains(normalized, "848x480") {
		switch {
		case strings.Contains(normalized, "dvd"):
			return qDVD
		case containsFold(normalized, "bluray"):
			return qBluray480
		}
		return qSDTV
	}
	if containsFold(normalized, "1280x720") {
		return pick(containsFold(normalized, "bluray"), qBluray720, qHDTV720)
	}
	if containsFold(normalized, "1920x1080") {
		return pick(containsFold(normalized, "bluray"), qBluray1080, qHDTV1080)
	}
	for _, c := range []struct {
		s string
		q Quality
	}{{"bluray720p", qBluray720}, {"bluray1080p", qBluray1080}, {"bluray2160p", qBluray2160}} {
		if containsFold(normalized, c.s) {
			return c.q
		}
	}
	if m, _ := otherSource.FindStringMatch(normalized); m != nil {
		if groupOK(m, "sdtv") {
			return qSDTV
		}
		if groupOK(m, "hdtv") {
			return qHDTV720
		}
	}
	return qUnknown
}

func pick(cond bool, a, b Quality) Quality {
	if cond {
		return a
	}
	return b
}
