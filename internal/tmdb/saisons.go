package tmdb

// Saisons comme à la diffusion (découpage de TheTVDB) : TMDB réunit parfois plusieurs saisons d'un anime en une seule,
// mais publie à côté des « groupes d'épisodes » tenus par ses contributeurs. Celui qui suit TheTVDB donne la saison et le
// numéro de chaque épisode ; les épisodes restent ceux de TMDB (mêmes identifiants).

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type groupInfo struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Type         int    `json:"type"` // 6 : production
	EpisodeCount int    `json:"episode_count"`
}

type groupDetails struct {
	Groups []struct {
		Name     string `json:"name"`
		Order    int    `json:"order"`
		Episodes []struct {
			ID    int `json:"id"`
			Order int `json:"order"`
		} `json:"episodes"`
	} `json:"groups"`
}

var (
	nomSaison   = regexp.MustCompile(`(?i)^\s*(?:season|saison)\s+(\d+)\b`)
	nomSpeciaux = regexp.MustCompile(`(?i)^\s*(specials?|sp[ée]ciaux|[ée]pisodes sp[ée]ciaux)\s*$`)
)

// candidats : les groupes qui peuvent suivre TheTVDB, le plus sûr d'abord : celui qui le dit, puis « Seasons » (production), le plus
// complet en tête. prefer : groupe déjà appliqué à la série, gardé tant qu'il convient.
func candidats(l []groupInfo, prefer string) []groupInfo {
	rang := func(g groupInfo) int {
		switch {
		case strings.Contains(strings.ToLower(g.Name), "tvdb"):
			return 1
		case g.Type == 6 && strings.EqualFold(strings.TrimSpace(g.Name), "seasons"):
			return 2
		}
		return 0
	}
	var out []groupInfo
	for _, g := range l {
		if rang(g) > 0 {
			out = append(out, g)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.ID == prefer) != (b.ID == prefer) {
			return a.ID == prefer
		}
		if rang(a) != rang(b) {
			return rang(a) < rang(b)
		}
		return a.EpisodeCount > b.EpisodeCount
	})
	return out
}

// Saisons lit les épisodes d'une série, rangés comme sur TheTVDB. group est le groupe suivi ; vide quand aucun ne convient : la
// numérotation de TMDB est alors rendue telle quelle.
func (c *Client) Saisons(ctx context.Context, tvID int, prefer string) (eps []Episode, group string, err error) {
	base, err := c.Episodes(ctx, tvID)
	if err != nil {
		return nil, "", err
	}
	var l struct {
		Results []groupInfo `json:"results"`
	}
	if err := c.get(ctx, fmt.Sprintf("/tv/%d/episode_groups", tvID), &l); err != nil {
		return nil, "", err
	}
	for _, g := range candidats(l.Results, prefer) {
		var d groupDetails
		if err := c.get(ctx, "/tv/episode_group/"+g.ID, &d); err != nil {
			return nil, "", err
		}
		if out, ok := ranger(base, d); ok {
			return out, g.ID, nil
		}
	}
	return base, "", nil
}

// ranger applique un groupe à la liste de TMDB. ok=false : le groupe oublie trop d'épisodes pour être suivi.
func ranger(base []Episode, d groupDetails) ([]Episode, bool) {
	rang := make(map[int]int, len(base)) // identifiant → indice
	speciaux, normaux := 0, 0
	for i, e := range base {
		rang[e.ID] = i
		if e.Season == 0 {
			speciaux = max(speciaux, e.Number)
		} else {
			normaux++
		}
	}
	out := append([]Episode(nil), base...)
	place := map[int]bool{}  // indices rangés par le groupe
	special := func(i int) { // un spécial garde son numéro chez TMDB ; un épisode normal qui le devient prend la suite
		if place[i] = true; base[i].Season > 0 {
			speciaux++
			out[i].Season, out[i].Number = 0, speciaux
		}
	}
	sort.SliceStable(d.Groups, func(i, j int) bool { return d.Groups[i].Order < d.Groups[j].Order })
	compte := map[int]int{} // épisodes déjà rangés par saison
	saison := 0
	for _, g := range d.Groups {
		sort.SliceStable(g.Episodes, func(i, j int) bool { return g.Episodes[i].Order < g.Episodes[j].Order })
		var idx []int
		tous := true // que des spéciaux chez TMDB
		for _, e := range g.Episodes {
			if i, ok := rang[e.ID]; ok && !place[i] {
				idx = append(idx, i)
				tous = tous && base[i].Season == 0
			}
		}
		if len(idx) == 0 {
			continue
		}
		if tous || nomSpeciaux.MatchString(g.Name) {
			for _, i := range idx {
				special(i)
			}
			continue
		}
		n := saison + 1
		if m := nomSaison.FindStringSubmatch(g.Name); m != nil { // « Season 3: Part 2 » prolonge la saison 3
			if v, _ := strconv.Atoi(m[1]); v > 0 {
				n = v
			}
		}
		saison = n
		for _, i := range idx {
			if place[i] {
				continue
			}
			compte[n]++
			place[i], out[i].Season, out[i].Number = true, n, compte[n]
		}
	}
	// ce que le groupe ne range pas : des épisodes plus récents que lui, ou des oublis
	order := make([]int, 0, len(base))
	for i, e := range base {
		if e.Season > 0 {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool {
		x, y := base[order[a]], base[order[b]]
		return x.Season < y.Season || x.Season == y.Season && x.Number < y.Number
	})
	dernier := -1
	for k, i := range order {
		if place[i] && out[i].Season > 0 {
			dernier = k
		}
	}
	if dernier < 0 {
		return nil, false
	}
	oublis := 0
	for _, i := range order[:dernier] {
		if !place[i] {
			oublis++
			special(i)
		}
	}
	if oublis*50 > normaux { // plus de 2 % : groupe incomplet
		return nil, false
	}
	avant := order[dernier]
	n := out[avant].Season
	for _, i := range order[dernier+1:] {
		// nouvelle saison chez TMDB, ou longue pause de diffusion : c'est une nouvelle saison
		if base[i].Season != base[avant].Season || longBreak(base[avant].AirDate, base[i].AirDate) {
			n++
		}
		compte[n]++
		out[i].Season, out[i].Number = n, compte[n]
		avant = i
	}
	return out, true
}
