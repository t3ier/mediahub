package jobs

import (
	"fmt"
	"regexp"
	"time"

	"mediahub/internal/fr"
	"mediahub/internal/grab"
	"mediahub/internal/search"
)

var secretInURL = regexp.MustCompile(`(?i)(apikey|passkey|api_key|token)=[^&\s"]+`)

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
		if len(x.Res.Rejections) > 0 {
			r := x.Res.Rejections[0]
			count[r.Code]++
			sample[r.Code] = r.Message
		}
	}
	switch {
	case approved > 0:
		return fmt.Sprintf("Releases acceptables : %d", approved)
	case refused > 0:
		top := ""
		for c, n := range count {
			if top == "" || n > count[top] || n == count[top] && c < top {
				top = c
			}
		}
		if top == "" {
			return fmt.Sprintf("Releases trouvées : %d, toutes refusées", refused)
		}
		return fmt.Sprintf("Releases refusées : %d. Motif principal : %s", refused, fr.Rejection(sample[top]))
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
