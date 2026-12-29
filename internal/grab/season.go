package grab

import (
	"context"
	"sort"
	"time"

	"mediahub/internal/observe"
)

// Recherche d'une saison ou d'une série entière : les packs de plusieurs saisons, les packs de saison et les releases
// épisode par épisode sont comparés, et la meilleure combinaison est téléchargée (PlanSeries). Pour une saison :
//   - Aucun pack : la meilleure release de chaque épisode.
//   - Un pack : le pack, plus chaque épisode isolé strictement meilleur que lui (score de formats plus élevé à qualité
//     au moins égale). Ces épisodes ne sont importés qu'après le pack (colonne after_id) : ils remplacent son fichier.
//   - Si les épisodes isolés meilleurs que le pack couvrent toute la saison demandée, le pack est inutile.

// SeasonPlan est le résultat de la comparaison pour une saison.
type SeasonPlan struct {
	Pack     *observe.Candidate  // pack de saison retenu (nil : aucun)
	Episodes []observe.Candidate // releases d'épisode à télécharger (après le pack s'il y en a un)
}

func (s *Service) rank(c observe.Candidate) int {
	if s.QualityIndex == nil {
		return 0
	}
	return s.QualityIndex(c)
}

// beats : a remplace avantageusement b. Jamais de baisse de score ni de qualité ; au moins l'un des deux progresse.
func (s *Service) beats(a, b observe.Candidate) bool {
	ra, rb := s.rank(a), s.rank(b)
	if use, yes := s.prefer(a, b); use {
		return yes
	}
	if ra < rb || a.Result.Score < b.Result.Score {
		return false
	}
	return a.Result.Score > b.Result.Score || ra > rb
}

// prefer : sous la règle « score d'abord » du profil (use), dit si a remplace b.
func (s *Service) prefer(a, b observe.Candidate) (use, yes bool) {
	if s.Prefer == nil {
		return false, false
	}
	return s.Prefer(a, b)
}

func (s *Service) scoreFirst(a, b observe.Candidate) bool {
	use, _ := s.prefer(a, b)
	return use
}

// quality compare la définition puis la source de deux candidats.
func (s *Service) quality(a, b observe.Candidate) int {
	x, y := s.rank(a), s.rank(b)
	if x == y && s.Source != nil {
		x, y = s.Source(a), s.Source(b)
	}
	return max(-1, min(1, x-y))
}

// improves : a surclasse b assez pour justifier un second téléchargement (écart minimal du profil).
// L'avance d'un indexeur favorisé compte pour b, jamais pour a : un bonus seul ne lance pas de second téléchargement.
func (s *Service) improves(a, b observe.Candidate) bool {
	if lead := b.Result.Bonus - a.Result.Bonus; lead > 0 {
		r := *b.Result
		r.Score += lead
		b.Result = &r
	}
	if !s.beats(a, b) {
		return false
	}
	return s.MinGain == nil || s.rank(a) > s.rank(b) || s.scoreFirst(a, b) && s.quality(a, b) > 0 || a.Result.Score-b.Result.Score >= s.MinGain(a)
}

// PackEnough : un pack de la saison est téléchargeable (ou déjà couvert par un téléchargement en cours) et aucun épisode trouvé ne le surclasse.
func (s *Service) PackEnough(cands []observe.Candidate, season int) bool {
	var pack *observe.Candidate
	for _, c := range cands {
		r := c.Result
		if len(r.Episodes) == 0 && (r.Season == season && len(r.Seasons) == 0 || contains(r.Seasons, season)) && (s.eligible(c) == "" || s.overlap(c) != "") {
			if pack == nil || s.better(c, *pack) {
				cc := c
				pack = &cc
			}
		}
	}
	if pack == nil {
		return false
	}
	for _, c := range cands {
		if len(c.Result.Episodes) > 0 && c.Result.Season == season && s.improves(c, *pack) {
			return false
		}
	}
	return true
}

// PlanSeason compare les candidats d'une même saison (déjà approuvés et éligibles). wanted : épisodes demandés
// (sert seulement à savoir si les épisodes isolés rendent le pack inutile ; vide : le pack est toujours gardé).
func (s *Service) PlanSeason(cands []observe.Candidate, wanted []int) SeasonPlan {
	plan, _ := s.planSeason(cands, wanted, nil)
	return plan
}

// planSeason : comme PlanSeason, au-dessus d'un éventuel pack de plusieurs saisons (base) qui couvre déjà cette saison.
// Avec une base, un pack de saison n'est retenu que s'il la surclasse, et un épisode que s'il surclasse ce qui le couvre
// (le pack de saison retenu, sinon la base). covered : la base ne sert à rien pour cette saison (un pack de saison
// meilleur la remplace en entier, ou des épisodes meilleurs couvrent tout ce qui est demandé).
func (s *Service) planSeason(cands []observe.Candidate, wanted []int, base *observe.Candidate) (plan SeasonPlan, covered bool) {
	best := map[string]observe.Candidate{}
	for _, c := range cands {
		if len(c.Result.Episodes) == 0 {
			if base != nil && !s.improves(c, *base) {
				continue
			}
			if plan.Pack == nil || s.better(c, *plan.Pack) {
				cc := c
				plan.Pack = &cc
			}
			continue
		}
		k := ints(c.Result.Episodes)
		if cur, ok := best[k]; !ok || s.better(c, cur) {
			best[k] = c
		}
	}
	floor := plan.Pack
	if floor == nil {
		floor = base
	}
	groups := make([]observe.Candidate, 0, len(best))
	for _, c := range best {
		groups = append(groups, c)
	}
	// meilleurs d'abord ; à égalité, ordre stable par épisodes
	sort.Slice(groups, func(i, j int) bool {
		if s.better(groups[i], groups[j]) != s.better(groups[j], groups[i]) {
			return s.better(groups[i], groups[j])
		}
		return ints(groups[i].Result.Episodes) < ints(groups[j].Result.Episodes)
	})
	taken := map[int]bool{}
	for _, c := range groups {
		if floor != nil && !s.improves(c, *floor) {
			continue
		}
		dup := false
		for _, n := range c.Result.Episodes {
			dup = dup || taken[n]
		}
		if dup { // un fichier multi-épisodes et un épisode isolé se recouvrent : le meilleur est déjà pris
			continue
		}
		for _, n := range c.Result.Episodes {
			taken[n] = true
		}
		plan.Episodes = append(plan.Episodes, c)
	}
	sort.Slice(plan.Episodes, func(i, j int) bool {
		return ints(plan.Episodes[i].Result.Episodes) < ints(plan.Episodes[j].Result.Episodes)
	})
	all := len(wanted) > 0
	for _, n := range wanted {
		all = all && taken[n]
	}
	if all { // les épisodes isolés meilleurs couvrent toute la demande : le pack de saison est inutile
		plan.Pack = nil
	}
	return plan, all || plan.Pack != nil
}

// SeriesPlan : la meilleure combinaison pour plusieurs saisons d'une série.
//   - Multi : packs de plusieurs saisons retenus (sans saison commune entre eux).
//   - Seasons : par saison, le pack de saison et les épisodes qui surclassent ce qui les couvre.
//
// Ordre d'import : pack de plusieurs saisons, puis pack de saison, puis épisode ; chacun remplace les fichiers du précédent.
type SeriesPlan struct {
	Multi   []observe.Candidate
	Seasons map[int]SeasonPlan
}

// base : le pack de plusieurs saisons retenu qui couvre cette saison, ou nil.
func (p SeriesPlan) base(season int) *observe.Candidate {
	for i := range p.Multi {
		if contains(p.Multi[i].Result.Seasons, season) {
			return &p.Multi[i]
		}
	}
	return nil
}

// PlanSeries compare trois niveaux de releases (déjà approuvées et éligibles) : packs de plusieurs saisons, packs d'une
// saison, épisodes. wanted : épisodes demandés par saison ; une release d'une saison absente de wanted est ignorée, et
// un pack de plusieurs saisons n'est considéré que si toutes ses saisons sont demandées.
//
// Règle : on part du meilleur pack de plusieurs saisons ; dans chacune de ses saisons, un pack de saison qui le
// surclasse le remplace, et un épisode qui surclasse ce qui le couvre le remplace à son tour. Un pack de plusieurs
// saisons dont toutes les saisons sont mieux servies autrement est abandonné.
func (s *Service) PlanSeries(cands []observe.Candidate, wanted map[int][]int) SeriesPlan {
	plan := SeriesPlan{Seasons: map[int]SeasonPlan{}}
	var multis []observe.Candidate
	bySeason := map[int][]observe.Candidate{}
	for _, c := range cands {
		if len(c.Result.Seasons) == 0 {
			if _, ok := wanted[c.Result.Season]; ok {
				bySeason[c.Result.Season] = append(bySeason[c.Result.Season], c)
			}
			continue
		}
		// une intégrale est prise dès qu'il manque quelque chose dans l'une de ses saisons : l'import ne garde d'elle
		// que les épisodes manquants ou mieux notés que le fichier en place
		need := false
		for _, n := range c.Result.Seasons {
			_, w := wanted[n]
			need = need || w
		}
		if !need {
			continue
		}
		multis = append(multis, c)
	}
	// meilleurs d'abord ; à égalité, celui qui couvre le plus de saisons
	sort.SliceStable(multis, func(i, j int) bool {
		if s.better(multis[i], multis[j]) != s.better(multis[j], multis[i]) {
			return s.better(multis[i], multis[j])
		}
		return len(multis[i].Result.Seasons) > len(multis[j].Result.Seasons)
	})
	seasons := make([]int, 0, len(wanted))
	for n := range wanted {
		seasons = append(seasons, n)
	}
	sort.Ints(seasons)
	skip := map[int]bool{} // packs de plusieurs saisons abandonnés (indice dans multis)
	for {
		plan.Multi = nil
		used := map[int]bool{}
		var idx []int
		for i, m := range multis {
			free := !skip[i]
			for _, n := range m.Result.Seasons {
				free = free && !used[n]
			}
			if !free {
				continue
			}
			for _, n := range m.Result.Seasons {
				used[n] = true
			}
			plan.Multi = append(plan.Multi, m)
			idx = append(idx, i)
		}
		useless := -1
		covered := map[int]bool{}
		for _, n := range seasons {
			plan.Seasons[n], covered[n] = s.planSeason(bySeason[n], wanted[n], plan.base(n))
		}
		for k, m := range plan.Multi {
			all := true
			for _, n := range m.Result.Seasons {
				all = all && covered[n]
			}
			if all {
				useless = idx[k]
				break
			}
		}
		if useless < 0 {
			return plan
		}
		skip[useless] = true // tout ce qu'il apporte est mieux servi autrement : on recalcule sans lui
	}
}

// downloadID : identifiant du téléchargement qui vient d'être créé pour ce candidat.
func (s *Service) downloadID(c observe.Candidate) (id int64) {
	_ = s.DB.QueryRow(`SELECT id FROM download WHERE release_id=? AND title=? ORDER BY id DESC LIMIT 1`, c.ReleaseID, c.Item.Title).Scan(&id)
	return id
}

func candKey(c observe.Candidate) string {
	return c.Item.Indexer + "|" + c.Item.GUIDHash + "|" + c.Item.Title
}

// ProcessSeries applique PlanSeries et lance les téléchargements dans l'ordre : packs de plusieurs saisons, packs de
// saison, épisodes. Chaque téléchargement qui en remplace un autre porte son identifiant (after_id) : il n'est importé
// qu'après lui. Une release qui ne peut pas être envoyée est écartée et la comparaison est refaite sans elle.
func (s *Service) ProcessSeries(ctx context.Context, cands []observe.Candidate, wanted map[int][]int, now time.Time) (grabbed int, errs []error) {
	s.grabMu.Lock()
	defer s.grabMu.Unlock()
	if s.Mode == ModeOff || s.Mode == "" {
		return 0, nil
	}
	var ok []observe.Candidate
	for _, c := range cands {
		if c.Result.Kind != "series" {
			continue
		}
		if why := s.eligible(c); why != "" {
			s.log().Debug("release écartée", "titre", c.Item.Title, "raison", why)
			continue
		}
		ok = append(ok, c)
	}
	sent := map[string]int64{} // candidats déjà envoyés pendant cet appel
	failed := map[string]bool{}
	// send : envoie le candidat s'il ne l'est pas déjà. false : à écarter, il faut refaire le plan.
	send := func(c observe.Candidate, after int64) (int64, bool) {
		k := candKey(c)
		if id, done := sent[k]; done {
			return id, true
		}
		done, err := s.grab(ctx, c, now, after)
		if err != nil {
			errs = append(errs, err)
		}
		if !done {
			failed[k] = true
			return 0, false
		}
		grabbed++
		sent[k] = s.downloadID(c)
		return sent[k], true
	}
	for range len(ok) + 1 {
		var live []observe.Candidate
		for _, c := range ok {
			if !failed[candKey(c)] {
				live = append(live, c)
			}
		}
		plan := s.PlanSeries(live, wanted)
		if s.sendPlan(plan, send) || ctx.Err() != nil {
			break
		}
	}
	return grabbed, errs
}

// sendPlan envoie un plan complet ; false dès qu'un envoi échoue (le plan doit être recalculé sans ce candidat).
func (s *Service) sendPlan(plan SeriesPlan, send func(observe.Candidate, int64) (int64, bool)) bool {
	multiID := map[string]int64{}
	for _, m := range plan.Multi {
		id, ok := send(m, 0)
		if !ok {
			return false
		}
		multiID[candKey(m)] = id
	}
	seasons := make([]int, 0, len(plan.Seasons))
	for n := range plan.Seasons {
		seasons = append(seasons, n)
	}
	sort.Ints(seasons)
	for _, n := range seasons {
		sp := plan.Seasons[n]
		var after int64
		if b := plan.base(n); b != nil {
			after = multiID[candKey(*b)]
		}
		if sp.Pack != nil {
			id, ok := send(*sp.Pack, after)
			if !ok {
				return false
			}
			after = id
		}
		for _, c := range sp.Episodes {
			if _, ok := send(c, after); !ok {
				return false
			}
		}
	}
	return true
}

// ProcessSeason : une seule saison (packs de saison et épisodes). Voir ProcessSeries.
func (s *Service) ProcessSeason(ctx context.Context, cands []observe.Candidate, wanted []int, now time.Time) (grabbed int, errs []error) {
	bySeason := map[int][]int{}
	for _, c := range cands {
		if c.Result != nil && len(c.Result.Seasons) == 0 {
			bySeason[c.Result.Season] = wanted
		}
	}
	return s.ProcessSeries(ctx, cands, bySeason, now)
}

// waits : ce téléchargement remplace un épisode d'un pack qui n'est pas encore importé ; son import attend.
func (s *Service) waits(id int) bool {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM download d JOIN download p ON p.id=d.after_id
		WHERE d.id=? AND p.state IN ('grabbed','downloading','completed')`, id).Scan(&n)
	return n > 0
}

// packUseful : un pack (saison ou intégrale) n'est téléchargé de lui-même que s'il manque un épisode dans ses saisons,
// ou s'il surclasse au moins la moitié des fichiers déjà là (les épisodes isolés passent par leurs propres releases).
func (s *Service) packUseful(c observe.Candidate) bool {
	seasons := c.Result.Seasons
	if len(seasons) == 0 {
		seasons = []int{c.Result.Season}
	}
	var mediaID int64
	if s.DB.QueryRow(`SELECT id FROM media WHERE kind='series' AND src_id=?`, c.Result.MediaID).Scan(&mediaID) != nil {
		return true
	}
	today := time.Now().Format("2006-01-02")
	var owned []string
	for _, n := range seasons {
		// packed : un pack de cette saison a déjà été importé depuis la diffusion sans apporter l'épisode ; en prendre un
		// autre ne le ferait pas davantage (une release de l'épisode reste acceptée)
		rows, err := s.DB.Query(`SELECT COALESCE(f.relative_path,''), e.monitored, e.air_date, EXISTS(SELECT 1 FROM download d WHERE d.kind='series'
			AND d.media_src_id=? AND d.imported_at<>'' AND d.episodes='[]' AND d.grabbed_at>e.air_date
			AND (d.season=e.season OR EXISTS(SELECT 1 FROM json_each(NULLIF(d.seasons,'')) j WHERE j.value=e.season))) FROM episode e
			LEFT JOIN media_file f ON f.media_id=e.media_id AND f.src_id=e.file_src_id WHERE e.media_id=? AND e.season=?`, c.Result.MediaID, mediaID, n)
		if err != nil {
			return true
		}
		missing := false
		for rows.Next() {
			var rel, air string
			var mon, packed int
			if rows.Scan(&rel, &mon, &air, &packed) != nil {
				continue
			}
			if rel != "" {
				owned = append(owned, rel)
			} else if mon == 1 && air != "" && air <= today && packed == 0 {
				missing = true
			}
		}
		rows.Close()
		if missing {
			return true
		}
	}
	better := 0
	for _, rel := range owned {
		if s.replacesFile(mediaID, rel, "series", c.Result.MediaID, c.Result.QualityID, c.Result.Score) {
			better++
		}
	}
	share := 50
	if s.PackShare != nil {
		if v := s.PackShare(c); v > 0 {
			share = v
		}
	}
	return len(owned) == 0 || 100*better >= share*len(owned)
}

// stillThere : ce que la release apporte est toujours dans la bibliothèque (le film, ou chacun de ses épisodes).
func (s *Service) stillThere(c observe.Candidate) bool {
	var n int
	if c.Result.Kind == "movie" {
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM media m JOIN media_file f ON f.media_id=m.id WHERE m.kind='movie' AND m.src_id=?`, c.Result.MediaID).Scan(&n)
		return n > 0
	}
	for _, e := range c.Result.Episodes {
		if s.DB.QueryRow(`SELECT COUNT(*) FROM episode e JOIN media m ON m.id=e.media_id WHERE m.kind='series' AND m.src_id=? AND e.season=? AND e.number=?
			AND e.file_src_id<>0`, c.Result.MediaID, c.Result.Season, e).Scan(&n) != nil || n == 0 {
			return false
		}
	}
	return len(c.Result.Episodes) > 0
}
