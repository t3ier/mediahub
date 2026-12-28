package decide

import (
	"regexp"
	"slices"
	"sort"
	"strings"

	"mediahub/internal/decision"
)

// Noms des formats qui disent la langue.
const (
	FormatMulti  = "MULTi"
	FormatVOSTFR = "VOSTFR"
	FormatNoFR   = "Sans audio français"   // films et séries : la VF est exigée
	FormatNoSub  = "Ni français ni VOSTFR" // animes : le français à l'oreille ou en sous-titres est exigé
	frenchLang   = 2
)

var frenchAudio = regexp.MustCompile(`(?i)(^|[^a-z])(fr|fre|fra|french|truefrench|vf[a-z0-9]?|vof)([^a-z]|$)`)

// proveFrench : « MULTi » ne dit pas quelles langues. Il ne compte que si le français est prouvé : écrit dans le
// titre, groupe français connu, ou indexeur dont les MULTi contiennent le français. Sinon le bonus est retiré et la
// release est traitée comme sans français. Les pistes réelles ont le dernier mot après l'import.
func (a *App) proveFrench(title string, frenchIndexer bool, formats []int, p *decision.Profile) []int {
	id := func(name string) int {
		for n, x := range a.Formats {
			if x == name {
				return n
			}
		}
		return 0
	}
	group := slices.ContainsFunc(formats, func(f int) bool {
		return strings.HasPrefix(a.Formats[f], "Groupes FR") || strings.HasPrefix(a.Formats[f], "Groupes anime")
	})
	noSub, noFR := id(FormatNoSub), id(FormatNoFR)
	if group { // un groupe français n'écrit pas toujours la langue
		formats = slices.DeleteFunc(formats, func(f int) bool { return f == noSub })
	}
	multi := id(FormatMulti)
	if multi == 0 || !slices.Contains(formats, multi) || group || frenchIndexer || frenchAudio.MatchString(title) {
		return formats
	}
	formats = slices.DeleteFunc(formats, func(f int) bool { return f == multi })
	add := func(f int) {
		if f != 0 && p != nil && p.Score([]int{f}) < 0 && !slices.Contains(formats, f) {
			formats = append(formats, f)
		}
	}
	add(noFR)
	if !slices.Contains(formats, id(FormatVOSTFR)) {
		add(noSub)
	}
	sort.Ints(formats)
	return formats
}

func (e *Env) frenchIndexer(name string) bool { return slices.Contains(e.MultiLang[name], frenchLang) }
