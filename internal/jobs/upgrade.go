package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"mediahub/internal/decision"
	"mediahub/internal/grab"
	"mediahub/internal/observe"
	"mediahub/internal/search"
)

// Recherche de meilleures versions : les flux RSS captent les nouveautés au fil de l'eau, ces deux tâches rattrapent ce
// qu'ils ont manqué. Les sorties de moins d'un mois, dont les versions s'améliorent vite, ont la leur, plus fréquente.
const day = 24 * time.Hour

var errIncomplete = errors.New("passage interrompu")

const recentAge = 30 * day

// upgradeTarget : un film, un épisode récent, ou le reste d'une saison (une seule requête pour tous ses anciens épisodes).
type upgradeTarget struct {
	key      string
	id       int64
	season   int
	episodes []int
	owned    []int // cible « saison » : les épisodes en place qu'elle peut améliorer
	age      time.Duration
}

// upgradeTargets : ce qui a un fichier encore améliorable selon son profil, sorti depuis moins d'un mois (recent) ou
// plus tôt, du plus récent au plus ancien.
func (r *Runner) upgradeTargets(now time.Time, recent bool) ([]upgradeTarget, error) {
	env, err := observe.LoadEnv(r.Store.DB)
	if err != nil {
		return nil, err
	}
	age := func(date string) time.Duration {
		if len(date) >= 10 {
			if t, err := time.Parse("2006-01-02", date[:10]); err == nil {
				return now.Sub(t)
			}
		}
		return 365 * day
	}
	// les fichiers au plafond du profil ne coûtent aucune requête
	open := func(profile int, id int, version int, formats []int) bool {
		p := env.Radarr.Profiles[profile]
		return p == nil || p.UpgradeAllowed && p.CutoffNotMet(decision.QualityModel{ID: id, Revision: decision.Revision{Version: version}}, formats, nil)
	}
	var movies []struct {
		id, src, profile int
		date             string
	}
	rows, err := r.Store.DB.Query(`SELECT id, src_id, quality_profile_id, COALESCE(json_extract(raw,'$.digitalRelease'), json_extract(raw,'$.physicalRelease'), json_extract(raw,'$.inCinemas'), '')
		FROM media m WHERE kind='movie' AND monitored=1 AND EXISTS (SELECT 1 FROM media_file f WHERE f.media_id=m.id)`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m struct {
			id, src, profile int
			date             string
		}
		if rows.Scan(&m.id, &m.src, &m.profile, &m.date) == nil {
			movies = append(movies, m)
		}
	}
	rows.Close()
	type ep struct {
		id                           int64
		src, profile, season, number int
		date                         string
	}
	var eps []ep
	rows, err = r.Store.DB.Query(`SELECT m.id, m.src_id, m.quality_profile_id, e.season, e.number, e.air_date FROM episode e JOIN media m ON m.id=e.media_id
		WHERE m.kind='series' AND m.monitored=1 AND e.monitored=1 AND e.season>0 AND e.file_src_id<>0`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e ep
		if rows.Scan(&e.id, &e.src, &e.profile, &e.season, &e.number, &e.date) == nil {
			eps = append(eps, e)
		}
	}
	rows.Close()

	var out []upgradeTarget
	add := func(t upgradeTarget) {
		if (t.age <= recentAge) == recent {
			out = append(out, t)
		}
	}
	for _, m := range movies {
		if f := env.MovieFile(m.src); f == nil || open(m.profile, f.QualityID, f.Version, f.Formats) {
			add(upgradeTarget{key: fmt.Sprintf("%d", m.id), id: int64(m.id), age: age(m.date)})
		}
	}
	old := map[string]int{} // saison -> position dans olds
	var olds []upgradeTarget
	for _, e := range eps {
		refs := env.Episodes(e.src, e.season, []int{e.number})
		if len(refs) == 1 && refs[0].File != nil {
			p := env.Sonarr.Profiles[e.profile]
			f := refs[0].File
			if p != nil && !(p.UpgradeAllowed && p.CutoffNotMet(decision.QualityModel{ID: f.QualityID, Revision: decision.Revision{Version: f.Version}}, f.Formats, nil)) {
				continue
			}
		}
		a := age(e.date)
		if a <= recentAge {
			add(upgradeTarget{key: fmt.Sprintf("%d:%d:%d", e.id, e.season, e.number), id: e.id, season: e.season, episodes: []int{e.number}, age: a})
			continue
		}
		k := fmt.Sprintf("%d:%d", e.id, e.season)
		i, ok := old[k]
		if !ok {
			i = len(olds)
			old[k] = i
			olds = append(olds, upgradeTarget{key: k, id: e.id, season: e.season, age: a})
		}
		olds[i].age = min(olds[i].age, a)
		olds[i].owned = append(olds[i].owned, e.number)
	}
	for _, t := range olds {
		add(t)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].age < out[j].age })
	return out, nil
}

// autoUpgrade lance la tâche key (« upgrades-recent » ou « upgrades-old ») à son intervalle. La date du passage n'est
// notée qu'à sa fin : interrompu par un redémarrage, il reprend là où il en était.
func (r *Runner) autoUpgrade(ctx context.Context, now time.Time, key string) {
	st, forced := r.task(key), r.forced(key)
	every := time.Duration(st.Value) * time.Minute
	if key == "upgrades-old" {
		every = time.Duration(st.Value) * day
	}
	if !forced {
		if !st.Enabled || !AutoSearchOn(r.Store) {
			return
		}
		if last, ok, _ := r.Store.Setting(key + ".last_run"); ok {
			if t, err := time.Parse(time.RFC3339, last); err == nil && now.Sub(t) < every {
				return
			}
		}
	}
	svc := r.service()
	if svc == nil || svc.Mode != grab.ModeLive || LibraryProblem(r.Cfg) != "" || !r.upgradeMu.TryLock() {
		return // l'autre passe est en cours : ce sera à la minute suivante
	}
	go func() {
		defer r.upgradeMu.Unlock()
		c, cancel := context.WithTimeout(ctx, 12*time.Hour)
		defer cancel()
		skip := every / 2 // cherché il y a peu (passage interrompu) : pas redemandé
		if forced {
			skip = 0
		}
		n, g, err := r.searchUpgrades(c, key, skip, 5*time.Second)
		if ctx.Err() != nil || errors.Is(err, errIncomplete) {
			return // passage incomplet : il reprendra à la minute suivante, sans redemander ce qui est fait
		}
		r.Store.SetSetting(key+".last_run", now.UTC().Format(time.RFC3339))
		if err != nil {
			r.Log.Warn("recherche de meilleures versions", "err", err)
			r.Store.RecordJob(key, false, err.Error())
			return
		}
		r.Log.Info("recherche de meilleures versions", "tâche", key, "cibles", n, "téléchargements", g)
		r.Store.RecordJob(key, true, fmt.Sprintf("recherches : %d, téléchargements lancés : %d", n, g))
	}()
}

func (r *Runner) searchUpgrades(ctx context.Context, key string, skip, pause time.Duration) (searched, grabbed int, err error) {
	done := map[string]int64{}
	if v, ok, _ := r.Store.Setting(key + ".done"); ok {
		_ = json.Unmarshal([]byte(v), &done)
	}
	targets, err := r.upgradeTargets(r.now(), key == "upgrades-recent")
	if err != nil {
		return 0, 0, err
	}
	kept := map[string]int64{} // ce qui n'est plus une cible sort de la mémoire
	for _, t := range targets {
		if at, ok := done[t.key]; ok {
			kept[t.key] = at
		}
	}
	defer r.busy(key)()
	again := map[string]bool{} // cherchées pendant la pause d'un indexeur : reprises une fois, à la fin
	for i := 0; i < len(targets); i++ {
		t := targets[i]
		r.progress(key, i, len(targets))
		if at, ok := kept[t.key]; ok && !again[t.key] && r.now().Sub(time.Unix(at, 0)) < skip {
			continue
		}
		if why := r.DiskShort(0); why != "" {
			return searched, grabbed, fmt.Errorf("%s", why)
		}
		if !r.waitIndexers(ctx, again[t.key]) || ctx.Err() != nil {
			return searched, grabbed, errIncomplete
		}
		if searched > 0 {
			select {
			case <-time.After(pause):
			case <-ctx.Done():
				return searched, grabbed, ctx.Err()
			}
		}
		target, ok := search.TargetFor(r.Store.DB, t.id, t.season, t.episodes)
		if !ok {
			continue
		}
		searched++
		results, errs := r.Search(ctx, target)
		if !again[t.key] && paused(errs) {
			again[t.key] = true
			targets = append(targets, t)
		}
		for _, e := range errs {
			r.Log.Debug("recherche de meilleures versions", "titre", target.Title, "err", e)
		}
		if cands := search.Candidates(results); len(cands) > 0 {
			env, err := observe.LoadEnv(r.Store.DB)
			if err != nil {
				return searched, grabbed, err
			}
			if len(t.owned) > 0 { // saison : packs et épisodes comparés entre eux, jamais les deux pour la même chose
				grabbed += r.upgradeSeason(ctx, cands, map[int][]int{t.season: t.owned})
			} else {
				grabbed += r.automation(ctx, env, cands, r.now())
			}
		}
		if ctx.Err() == nil {
			kept[t.key] = r.now().Unix()
			b, _ := json.Marshal(kept)
			_ = r.Store.SetSetting(key+".done", string(b))
		}
	}
	return searched, grabbed, nil
}

func (r *Runner) upgradeSeason(ctx context.Context, cands []observe.Candidate, wanted map[int][]int) int {
	svc := r.service()
	if svc == nil || LibraryProblem(r.Cfg) != "" {
		return 0
	}
	svc.SeedMinutes = observe.SeedMinutes(r.Store.DB)
	svc.Priority, svc.Bonus = observe.Priorities(r.Store.DB), observe.Bonuses(r.Store.DB)
	n, errs := svc.ProcessSeries(ctx, cands, wanted, r.now())
	for _, e := range errs {
		r.Log.Warn("téléchargement automatique", "err", e)
	}
	return n
}
