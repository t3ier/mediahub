package decide

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mediahub/internal/parser"
)

// Packs couvrant plusieurs saisons (« S01-S04 », « S01 S02 S03 », « Saison 1 à 4 », « Intégrale », « Complete Series »).
// L'analyseur de titres (repris de Sonarr) ne retient que la première saison : sans ce complément, un tel pack serait
// pris pour un pack de la saison 1.

var (
	// plage : S01-S04, S01-04, S01 à S04, Saison 1 à 4, Saisons 1-3, Season 1 to 5
	seasonRange = regexp.MustCompile(`(?i)(?:^|[ ._\[(-])(?:s|saisons?|seasons?)[ ._]?(\d{1,2})[ ._]*(?:-|–|à|a|au|to)[ ._]*(?:s|saisons?|seasons?)?[ ._]?(\d{1,2})(?:$|[ ._\])-])`)
	// saison seule, non suivie d'un numéro d'épisode : S01, Saison 2
	seasonToken = regexp.MustCompile(`(?i)(?:^|[ ._\[(-])(?:s|saisons?[ ._]?|seasons?[ ._]?)(\d{1,2})(?:$|[ ._\])-])`)
	// toute la série, sans numéro de saison
	completeWord = regexp.MustCompile(`(?i)(?:^|[ ._\[(-])(int[ée]grale?s?|(?:the[ ._])?complete[ ._]series|complete|all[ ._]seasons|toutes[ ._]les[ ._]saisons)(?:$|[ ._\])-])`)
	yearToken    = regexp.MustCompile(`[ ._\[(-](?:19|20)\d{2}[\])]?([ ._\[(-])`)
	episodeToken = regexp.MustCompile(`(?i)(?:^|[ ._\[(-])s\d{1,2}[ ._-]?e\d{1,3}|\d{1,2}x\d{2,3}`)
)

// multiSeason reconnaît un pack de plusieurs saisons dans un titre de release.
//   - seasons : saisons explicitement nommées (plage ou liste), triées ; vide avec all=true : toute la série.
//   - norm : le même titre réécrit comme un pack de la saison 1 (« Titre.S01.reste »), que l'analyseur sait lire :
//     il sert à retrouver la série, la qualité et les langues.
func multiSeason(title string) (seasons []int, all bool, norm string, ok bool) {
	if episodeToken.MatchString(title) {
		return nil, false, "", false // « S01E02 » : jamais un pack de plusieurs saisons
	}
	// L'analyseur y lit un épisode (« [Groupe] Titre S2 - 05 », numéro absolu d'anime…) : ce n'est pas un pack.
	// « Titre.2014.INTEGRALE » : sans retirer l'année, l'analyseur y lit la saison 20, épisode 14.
	probe := title
	if completeWord.MatchString(title) {
		probe = yearToken.ReplaceAllString(title, "$1")
	}
	if info := parser.ParseEpisode(probe); info != nil && (len(info.EpisodeNumbers) > 0 || len(info.AbsoluteEpisodeNumbers) > 0 || info.IsDaily) {
		return nil, false, "", false
	}
	cut := len(title)
	set := map[int]bool{}
	mark := func(loc []int) {
		if loc != nil && loc[0] < cut {
			cut = loc[0]
		}
	}
	if m := seasonRange.FindStringSubmatchIndex(title); m != nil {
		a, _ := strconv.Atoi(title[m[2]:m[3]])
		b, _ := strconv.Atoi(title[m[4]:m[5]])
		if a > 0 && b > a && b-a < 40 {
			for n := a; n <= b; n++ {
				set[n] = true
			}
			mark(m)
		}
	}
	rest := title
	off := 0
	for {
		m := seasonToken.FindStringSubmatchIndex(rest)
		if m == nil {
			break
		}
		if n, _ := strconv.Atoi(rest[m[2]:m[3]]); n > 0 {
			set[n] = true
			mark([]int{off + m[0]})
		}
		// le séparateur final peut ouvrir le jeton suivant (« S01.S02 ») : on ne le consomme pas
		step := m[3]
		rest, off = rest[step:], off+step
	}
	cw := completeWord.FindStringIndex(title)
	switch {
	case len(set) >= 2:
		// « S01.S05 » accompagné ou non de « Intégrale » : de la première à la dernière saison nommée
		lo, hi := 100, 0
		for n := range set {
			if n < lo {
				lo = n
			}
			if n > hi {
				hi = n
			}
		}
		for n := lo; n <= hi; n++ {
			seasons = append(seasons, n)
		}
		sort.Ints(seasons)
	case len(set) == 0 && cw != nil:
		all = true
	default:
		return nil, false, "", false // une seule saison (même « S01 COMPLETE ») : pack de saison ordinaire
	}
	mark(cw)
	head := strings.TrimRight(title[:cut], " ._-[(")
	if head == "" {
		return nil, false, "", false
	}
	tail := title[cut:]
	tail = seasonRange.ReplaceAllString(tail, ".")
	for seasonToken.MatchString(tail) {
		tail = seasonToken.ReplaceAllString(tail, ".")
	}
	tail = completeWord.ReplaceAllString(tail, ".")
	norm = head + ".S01." + strings.TrimLeft(tail, " ._-")
	return seasons, all, norm, true
}
