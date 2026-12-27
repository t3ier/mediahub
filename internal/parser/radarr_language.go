package parser

import (
	"strings"

	"github.com/dlclark/regexp2"
)

// Identifiants de langue de Radarr 6.4.4 (Language.cs) : ils diffèrent de ceux de Sonarr
// à partir de Hindi.
const (
	rlUnknown      = 0
	rlEnglish      = 1
	rlFrench       = 2
	rlSpanish      = 3
	rlGerman       = 4
	rlItalian      = 5
	rlDanish       = 6
	rlDutch        = 7
	rlJapanese     = 8
	rlIcelandic    = 9
	rlChinese      = 10
	rlRussian      = 11
	rlPolish       = 12
	rlVietnamese   = 13
	rlSwedish      = 14
	rlNorwegian    = 15
	rlFinnish      = 16
	rlTurkish      = 17
	rlPortuguese   = 18
	rlFlemish      = 19
	rlGreek        = 20
	rlKorean       = 21
	rlHungarian    = 22
	rlHebrew       = 23
	rlLithuanian   = 24
	rlCzech        = 25
	rlHindi        = 26
	rlRomanian     = 27
	rlThai         = 28
	rlBulgarian    = 29
	rlPortugueseBR = 30
	rlArabic       = 31
	rlUkrainian    = 32
	rlPersian      = 33
	rlBengali      = 34
	rlSlovak       = 35
	rlLatvian      = 36
	rlSpanishLat   = 37
	rlCatalan      = 38
	rlTamil        = 43
	rlTelugu       = 45
	rlMalayalam    = 48
	rlKannada      = 49
	rlAlbanian     = 50
	rlAfrikaans    = 51
	rlMarathi      = 52
	rlTagalog      = 53
	rlUrdu         = 54
	rlRomansh      = 55
	rlMongolian    = 56
	rlGeorgian     = 57
	rlOriginal     = -2
)

var (
	rLanguageRe = mustRe(`(?:\W|_|^)(?<english>\beng\b)|
		(?<italian>\b(?:ita|italian)\b)|
		(?<german>(?:swiss)?german\b|videomann|ger[. ]dub|\bger\b)|
		(?<flemish>flemish)|
		(?<bulgarian>bgaudio)|
		(?<romanian>rodubbed)|
		(?<brazilian>\b(dublado|pt-BR)\b)|
		(?<greek>greek)|
		(?<french>\b(?:FR|VO|VF|VFF|VFQ|VFI|VF2|TRUEFRENCH|FRENCH|FRE|FRA)\b)|
		(?<russian>\b(?:rus|ru)\b)|
		(?<hungarian>\b(?:HUNDUB|HUN)\b)|
		(?<hebrew>\b(?:HebDub|HebDubbed)\b)|
		(?<polish>\b(?:PL\W?DUB|DUB\W?PL|LEK\W?PL|PL\W?LEK)\b)|
		(?<chinese>\[(?:CH[ST]|BIG5|GB)\]|简|繁|字幕)|
		(?<ukrainian>(?:(?:\dx)?UKR))|
		(?<spanish>\b(?:español|castellano)\b)|
		(?<catalan>\b(?:catalan?|catalán|català)\b)|
		(?<latvian>\b(?:lat|lav|lv)\b)|
		(?<telugu>\btel\b)|
		(?<vietnamese>\bVIE\b)|
		(?<japanese>\bJAP\b)|
		(?<korean>\bKOR\b)|
		(?<urdu>\burdu\b)|
		(?<romansh>\b(?:romansh|rumantsch|romansch)\b)|
		(?<mongolian>\b(?:mongolian|khalkha)\b)|
		(?<georgian>\b(?:georgian|geo|ka|kat)\b)|
		(?<original>\b(?:orig|original)\b)`, ic|regexp2.IgnorePatternWhitespace)
	rCaseSensitiveLang = mustRe(`(?:(?i)(?<!SUB[\W|_|^]))(?:(?<english>\bEN\b)|
		(?<lithuanian>\bLT\b)|
		(?<czech>\bCZ\b)|
		(?<polish>\bPL\b)|
		(?<bulgarian>\bBG\b)|
		(?<slovak>\bSK\b)|
		(?<german>\bDE\b)|
		(?<spanish>\b(?<!DTS[._ -])ES\b))(?:(?i)(?![\W|_|^]SUB))`, regexp2.IgnorePatternWhitespace)
	rGermanDualRe  = mustRe(`(?<!WEB[-_. ]?)\bDL\b`, ic)
	rGermanMultiRe = mustRe(`\bML\b`, ic)
)

// Sous-chaînes cherchées dans le titre en minuscules, dans l'ordre de Radarr.
var rWordLanguages = []struct {
	words []string
	lang  int
}{
	{[]string{"english"}, rlEnglish}, {[]string{"spanish"}, rlSpanish}, {[]string{"danish"}, rlDanish},
	{[]string{"dutch"}, rlDutch}, {[]string{"japanese"}, rlJapanese}, {[]string{"icelandic"}, rlIcelandic},
	{[]string{"mandarin", "cantonese", "chinese"}, rlChinese}, {[]string{"korean"}, rlKorean},
	{[]string{"russian"}, rlRussian}, {[]string{"romanian"}, rlRomanian}, {[]string{"hindi"}, rlHindi},
	{[]string{"arabic"}, rlArabic}, {[]string{"thai"}, rlThai}, {[]string{"bulgarian"}, rlBulgarian},
	{[]string{"polish"}, rlPolish}, {[]string{"vietnamese"}, rlVietnamese}, {[]string{"swedish"}, rlSwedish},
	{[]string{"norwegian"}, rlNorwegian}, {[]string{"finnish"}, rlFinnish}, {[]string{"turkish"}, rlTurkish},
	{[]string{"portuguese"}, rlPortuguese}, {[]string{"brazilian"}, rlPortugueseBR}, {[]string{"hungarian"}, rlHungarian},
	{[]string{"hebrew"}, rlHebrew}, {[]string{"ukrainian"}, rlUkrainian}, {[]string{"persian"}, rlPersian},
	{[]string{"bengali"}, rlBengali}, {[]string{"slovak"}, rlSlovak}, {[]string{"latvian"}, rlLatvian},
	{[]string{"latino"}, rlSpanishLat}, {[]string{"tamil"}, rlTamil}, {[]string{"telugu"}, rlTelugu},
	{[]string{"malayalam"}, rlMalayalam}, {[]string{"kannada"}, rlKannada}, {[]string{"albanian"}, rlAlbanian},
	{[]string{"afrikaans"}, rlAfrikaans}, {[]string{"marathi"}, rlMarathi}, {[]string{"tagalog"}, rlTagalog},
}

// Ordre d'ajout des langues pour la regex sensible à la casse.
var rCaseGroupOrder = []struct {
	group string
	lang  int
}{
	{"english", rlEnglish}, {"lithuanian", rlLithuanian}, {"czech", rlCzech}, {"polish", rlPolish},
	{"bulgarian", rlBulgarian}, {"slovak", rlSlovak}, {"spanish", rlSpanish}, {"german", rlGerman},
}

// Ordre d'ajout des langues pour la regex insensible à la casse.
var rRegexGroupOrder = []struct {
	group string
	lang  int
}{
	{"english", rlEnglish}, {"italian", rlItalian}, {"german", rlGerman}, {"flemish", rlFlemish},
	{"greek", rlGreek}, {"french", rlFrench}, {"russian", rlRussian}, {"bulgarian", rlBulgarian},
	{"brazilian", rlPortugueseBR}, {"hungarian", rlHungarian}, {"hebrew", rlHebrew}, {"polish", rlPolish},
	{"chinese", rlChinese}, {"spanish", rlSpanish}, {"catalan", rlCatalan}, {"ukrainian", rlUkrainian},
	{"latvian", rlLatvian}, {"romanian", rlRomanian}, {"telugu", rlTelugu}, {"vietnamese", rlVietnamese},
	{"japanese", rlJapanese}, {"korean", rlKorean}, {"urdu", rlUrdu}, {"romansh", rlRomansh},
	{"mongolian", rlMongolian}, {"georgian", rlGeorgian}, {"original", rlOriginal},
}

// ParseRadarrLanguages reproduit LanguageParser.ParseLanguages de Radarr.
func ParseRadarrLanguages(title string) []int {
	lower := strings.ToLower(title)
	var langs []int
	for _, wl := range rWordLanguages {
		for _, w := range wl.words {
			if strings.Contains(lower, w) {
				langs = append(langs, wl.lang)
				break
			}
		}
	}
	for m, _ := rCaseSensitiveLang.FindStringMatch(title); m != nil; m, _ = rCaseSensitiveLang.FindNextMatch(m) {
		for _, c := range rCaseGroupOrder {
			if groupOK(m, c.group) {
				langs = append(langs, c.lang)
			}
		}
	}
	for m, _ := rLanguageRe.FindStringMatch(title); m != nil; m, _ = rLanguageRe.FindNextMatch(m) {
		for _, c := range rRegexGroupOrder {
			if groupOK(m, c.group) {
				langs = append(langs, c.lang)
			}
		}
	}
	if len(langs) == 0 {
		langs = append(langs, rlUnknown)
	}
	if len(langs) == 1 && langs[0] == rlGerman {
		if matched(rGermanDualRe, title) {
			langs = append(langs, rlOriginal)
		} else if matched(rGermanMultiRe, title) {
			langs = append(langs, rlOriginal, rlEnglish)
		}
	}
	return distinct(langs)
}
