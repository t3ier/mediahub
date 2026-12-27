package parser

import (
	"strings"

	"github.com/dlclark/regexp2"
)

// Identifiants de langue de Sonarr/Radarr.
const (
	LangUnknown          = 0
	LangEnglish          = 1
	LangFrench           = 2
	LangSpanish          = 3
	LangGerman           = 4
	LangItalian          = 5
	LangDanish           = 6
	LangDutch            = 7
	LangJapanese         = 8
	LangIcelandic        = 9
	LangChinese          = 10
	LangRussian          = 11
	LangPolish           = 12
	LangVietnamese       = 13
	LangSwedish          = 14
	LangNorwegian        = 15
	LangFinnish          = 16
	LangTurkish          = 17
	LangPortuguese       = 18
	LangFlemish          = 19
	LangGreek            = 20
	LangKorean           = 21
	LangHungarian        = 22
	LangHebrew           = 23
	LangLithuanian       = 24
	LangCzech            = 25
	LangArabic           = 26
	LangHindi            = 27
	LangBulgarian        = 28
	LangMalayalam        = 29
	LangUkrainian        = 30
	LangSlovak           = 31
	LangThai             = 32
	LangPortugueseBrazil = 33
	LangSpanishLatino    = 34
	LangRomanian         = 35
	LangLatvian          = 36
	LangCatalan          = 38
	LangAzerbaijani      = 47
	LangUzbek            = 48
	LangUrdu             = 50
	LangRomansh          = 51
	LangGeorgian         = 52
	LangIrish            = 53
	LangOriginal         = -2
)

var (
	cleanSeriesTitleRe = mustRe(`.*?[_. ](S\d{2}(?:E\d{2,4})*[_. ].*)`, ic)
	languageRe         = mustRe(`(?:\W|_)(?<english>\b(?:ing|eng)\b)|(?<italian>\b(?:ita|italian)\b)|(?<german>german\b|videomann|ger[. ]dub)|(?<flemish>flemish)|(?<greek>greek)|(?<french>(?:\W|_)(?:FR|VF|VF2|VFF|VFI|VFQ|TRUEFRENCH|FRENCH)(?:\W|_))|(?<russian>\b(?:rus|ru)\b)|(?<hungarian>\b(?:HUNDUB|HUN)\b)|(?<hebrew>\bHebDub\b)|(?<polish>\b(?:PL\W?DUB|DUB\W?PL|LEK\W?PL|PL\W?LEK)\b)|(?<chinese>\[(?:CH[ST]|BIG5|GB)\]|简|繁|字幕)|(?<bulgarian>\bbgaudio\b)|(?<spanish>\b(?:español|castellano|esp|spa(?!\(Latino\)))\b)|(?<ukrainian>\b(?:\dx?)?(?:ukr))|(?<thai>\b(?:THAI)\b)|(?<romanian>\b(?:RoDubbed|ROMANIAN)\b)|(?<catalan>[-,. ]cat[. ](?:DD|subs)|\b(?:catalan|catalán)\b)|(?<latvian>\b(?:lat|lav|lv)\b)|(?<turkish>\b(?:tur)\b)|(?<original>\b(?:orig|original)\b)`, ic)
	caseSensitiveLang  = mustRe(`(?:(?i)(?<!SUB[\W|_|^]))(?:(?<lithuanian>\bLT\b)|(?<czech>\bCZ\b)|(?<polish>\bPL\b)|(?<bulgarian>\bBG\b)|(?<slovak>\bSK\b))(?:(?i)(?![\W|_|^]SUB))`, 0)
	germanDualRe       = mustRe(`(?<!WEB[-_. ]?)\bDL\b`, ic)
	germanMultiRe      = mustRe(`\bML\b`, ic)
)

// Mots entiers cherchés dans le titre en minuscules, dans l'ordre de Sonarr.
var wordLanguages = []struct {
	words []string
	lang  int
}{
	{[]string{"spanish"}, LangSpanish}, {[]string{"danish"}, LangDanish}, {[]string{"dutch"}, LangDutch},
	{[]string{"japanese"}, LangJapanese}, {[]string{"icelandic"}, LangIcelandic},
	{[]string{"mandarin", "cantonese", "chinese"}, LangChinese}, {[]string{"korean"}, LangKorean},
	{[]string{"russian"}, LangRussian}, {[]string{"polish"}, LangPolish}, {[]string{"vietnamese"}, LangVietnamese},
	{[]string{"swedish"}, LangSwedish}, {[]string{"norwegian"}, LangNorwegian}, {[]string{"finnish"}, LangFinnish},
	{[]string{"turkish"}, LangTurkish}, {[]string{"portuguese"}, LangPortuguese}, {[]string{"hungarian"}, LangHungarian},
	{[]string{"hebrew"}, LangHebrew}, {[]string{"arabic"}, LangArabic}, {[]string{"hindi"}, LangHindi},
	{[]string{"malayalam"}, LangMalayalam}, {[]string{"ukrainian"}, LangUkrainian}, {[]string{"bulgarian"}, LangBulgarian},
	{[]string{"slovak"}, LangSlovak}, {[]string{"brazilian", "dublado"}, LangPortugueseBrazil},
	{[]string{"latino"}, LangSpanishLatino}, {[]string{"latvian"}, LangLatvian},
}

// Ordre dans lequel Sonarr ajoute les langues trouvées par les groupes nommés (insensibles à la casse).
var regexGroupOrder = []struct {
	group string
	lang  int
}{
	{"english", LangEnglish}, {"italian", LangItalian}, {"german", LangGerman}, {"flemish", LangFlemish},
	{"greek", LangGreek}, {"french", LangFrench}, {"russian", LangRussian}, {"hungarian", LangHungarian},
	{"hebrew", LangHebrew}, {"polish", LangPolish}, {"chinese", LangChinese}, {"bulgarian", LangBulgarian},
	{"ukrainian", LangUkrainian}, {"spanish", LangSpanish}, {"thai", LangThai}, {"romanian", LangRomanian},
	{"catalan", LangCatalan}, {"latvian", LangLatvian}, {"turkish", LangTurkish}, {"urdu", LangUrdu},
	{"romansh", LangRomansh}, {"georgian", LangGeorgian}, {"irish", LangIrish}, {"japanese", LangJapanese},
	{"portuguese", LangPortuguese}, {"original", LangOriginal},
}

// ParseLanguages reproduit LanguageParser.ParseLanguages de Sonarr.
// `tokens` est la partie du titre après le numéro d'épisode (voir ReleaseTokens).
func ParseLanguages(tokens string) []int {
	title := tokens
	if m, _ := cleanSeriesTitleRe.FindStringMatch(title); m != nil && len(m.Groups()) > 1 {
		title = m.Groups()[1].String()
	}
	lower := strings.ToLower(title)
	var langs []int
	for _, wl := range wordLanguages {
		for _, w := range wl.words {
			if strings.Contains(lower, w) {
				langs = append(langs, wl.lang)
				break
			}
		}
	}
	langs = append(langs, regexLanguages(title)...)
	if strings.Contains(lower, "english") {
		langs = append(langs, LangEnglish)
	}
	if len(langs) == 0 {
		langs = append(langs, LangUnknown)
	}
	if len(langs) == 1 && langs[0] == LangGerman {
		if matched(germanDualRe, title) {
			langs = append(langs, LangOriginal)
		} else if matched(germanMultiRe, title) {
			langs = append(langs, LangOriginal, LangEnglish)
		}
	}
	return distinct(langs)
}

func regexLanguages(title string) []int {
	var langs []int
	if m, _ := caseSensitiveLang.FindStringMatch(title); m != nil {
		for _, c := range []struct {
			g string
			l int
		}{{"lithuanian", LangLithuanian}, {"czech", LangCzech}, {"polish", LangPolish}, {"bulgarian", LangBulgarian}, {"slovak", LangSlovak}} {
			if groupOK(m, c.g) {
				langs = append(langs, c.l)
			}
		}
	}
	for m, _ := languageRe.FindStringMatch(title); m != nil; m, _ = languageRe.FindNextMatch(m) {
		for _, c := range regexGroupOrder {
			if groupOK(m, c.group) {
				langs = append(langs, c.lang)
			}
		}
	}
	return langs
}

func distinct(in []int) []int {
	seen := map[int]bool{}
	var out []int
	for _, l := range in {
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out
}

var _ = regexp2.IgnoreCase
