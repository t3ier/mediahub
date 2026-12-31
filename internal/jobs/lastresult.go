package jobs

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"mediahub/internal/fr"
	"mediahub/internal/grab"
	"mediahub/internal/observe"
	"mediahub/internal/search"
)

var secretInURL = regexp.MustCompile(`(?i)(apikey|passkey|api_key|token)=[^&\s"]+`)

// maxMotifs : motifs de refus cités dans un résumé, les plus fréquents d'abord.
const maxMotifs = 4

// summary dit en une phrase ce qu'a donné une recherche.
func summary(results []search.Result, errs []error) string {
	count, sample := map[string]int{}, map[string]string{}
	approved, refused := 0, 0
	for _, x := range results {
		if x.Res == nil || x.Res.Approved() {
			approved++
			continue
		}
		refused++
		seen := map[string]bool{}
		for _, r := range x.Res.Rejections { // tous ses motifs : le premier seul cachait les autres
			if !seen[r.Code] {
				seen[r.Code] = true
				count[r.Code]++
				sample[r.Code] = r.Message
			}
		}
	}
	switch {
	case approved > 0:
		return fmt.Sprintf("Releases acceptables : %d", approved)
	case refused > 0:
		codes := make([]string, 0, len(count))
		for c := range count {
			codes = append(codes, c)
		}
		if len(codes) == 0 {
			return fmt.Sprintf("Releases trouvées : %d, toutes refusées", refused)
		}
		sort.Slice(codes, func(i, j int) bool {
			if count[codes[i]] != count[codes[j]] {
				return count[codes[i]] > count[codes[j]]
			}
			return codes[i] < codes[j]
		})
		if len(codes) == 1 {
			return fmt.Sprintf("Releases refusées : %d. Motif : %s", refused, fr.Rejection(sample[codes[0]]))
		}
		parts := make([]string, 0, maxMotifs)
		for _, c := range codes[:min(len(codes), maxMotifs)] {
			parts = append(parts, fmt.Sprintf("%s (%d)", fr.Rejection(sample[c]), count[c]))
		}
		return fmt.Sprintf("Releases refusées : %d. Motifs : %s", refused, strings.Join(parts, ", "))
	case len(errs) > 0:
		msg := []rune("Erreur : " + secretInURL.ReplaceAllString(errs[0].Error(), "$1=…"))
		if len(msg) > 200 {
			msg = append(msg[:200], '…')
		}
		return string(msg)
	}
	return "Aucune release trouvée"
}

func (r *Runner) noteResult(t search.Target, results []search.Result, errs []error) {
	episode := 0
	if len(t.Episodes) == 1 {
		episode = t.Episodes[0]
	}
	_, err := r.Store.DB.Exec(`INSERT INTO search_result(media_id, season, episode, message, at) SELECT id, ?, ?, ?, ? FROM media WHERE kind=? AND src_id=?
		ON CONFLICT(media_id, season, episode) DO UPDATE SET message=excluded.message, at=excluded.at`,
		t.Season, episode, summary(results, errs), r.now().UTC().Format(time.RFC3339), t.Kind, t.SrcID)
	if err != nil {
		r.Log.Warn("résultat de recherche non enregistré", "err", err)
	}
}

// noteNone : des releases étaient acceptables mais aucune n'a été téléchargée ; la raison principale remplace le
// simple décompte, sinon la recherche semble n'avoir rien trouvé.
func (r *Runner) noteNone(t search.Target, found, grabbed int, skips *grab.Skips) {
	why := skips.Main()
	if found == 0 || grabbed > 0 || why == "" {
		return
	}
	episode := 0
	if len(t.Episodes) == 1 {
		episode = t.Episodes[0]
	}
	_, err := r.Store.DB.Exec(`INSERT INTO search_result(media_id, season, episode, message, at) SELECT id, ?, ?, ?, ? FROM media WHERE kind=? AND src_id=?
		ON CONFLICT(media_id, season, episode) DO UPDATE SET message=excluded.message, at=excluded.at`,
		t.Season, episode, fmt.Sprintf("Releases acceptables : %d, aucune téléchargée : %s", found, why), r.now().UTC().Format(time.RFC3339), t.Kind, t.SrcID)
	if err != nil {
		r.Log.Warn("résultat de recherche non enregistré", "err", err)
	}
}

// Order rend les releases acceptées dans l'ordre où le téléchargement automatique les choisirait : la première est
// celle qu'il prendrait. Sans service de téléchargement, le meilleur score d'abord.
func (r *Runner) Order(results []search.Result) []string {
	var ok []search.Result
	for _, x := range results {
		if x.Res != nil && x.Res.Approved() {
			ok = append(ok, x)
		}
	}
	svc := r.service()
	cand := func(x search.Result) observe.Candidate {
		return observe.Candidate{Item: x.Item, Result: x.Res, ReleaseID: x.ReleaseID}
	}
	sort.SliceStable(ok, func(i, j int) bool {
		if svc != nil {
			return svc.Better(cand(ok[i]), cand(ok[j]))
		}
		return ok[i].Res.Score+ok[i].Res.Bonus > ok[j].Res.Score+ok[j].Res.Bonus
	})
	ids := make([]string, len(ok))
	for i, x := range ok {
		ids[i] = x.ID
	}
	return ids
}
