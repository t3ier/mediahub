// Package renumber migre la liste d'épisodes d'une série vers la numérotation TMDB (par exemple depuis TheTVDB).
// Les épisodes sont rapprochés par date de diffusion (puis par titre) ; les fichiers déjà présents restent attachés
// à leur épisode. Rien n'est appliqué si un fichier ne peut pas être rattaché sans ambiguïté.
package renumber

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"mediahub/internal/tmdb"
)

type Old struct {
	ID             int64
	Src            int64 // identifiant TMDB, négatif ; positif : venu de Sonarr
	Season, Number int
	Title, AirDate string
	Monitored      bool
	FileSrc        int64
	Absolute       int
}

type Match struct {
	Old    Old
	New    *tmdb.Episode // nil : non rattaché
	Method string        // date, date±1, titre, ordre
}

type Plan struct {
	Matches   []Match
	NewOnly   int // épisodes TMDB sans équivalent ancien
	Blocking  []string
	TotalNew  int
	WithFiles int
	Moves     int // épisodes (hors spéciaux) qui changent de numéro ou disparaissent
}

// regular distingue les épisodes normaux des spéciaux (saison 0) : on ne rapproche jamais les uns des autres.
func regular(season int) string {
	if season > 0 {
		return "n"
	}
	return "s"
}

// absolutes numérote les épisodes normaux à la suite, dans l'ordre des saisons : indice TMDB → numéro absolu.
func absolutes(nu []tmdb.Episode) map[int]int {
	order := make([]int, 0, len(nu))
	for i, e := range nu {
		if e.Season > 0 {
			order = append(order, i)
		}
	}
	sort.Slice(order, func(a, b int) bool {
		x, y := nu[order[a]], nu[order[b]]
		return x.Season*10000+x.Number < y.Season*10000+y.Number
	})
	out := map[int]int{}
	for n, i := range order {
		out[i] = n + 1
	}
	return out
}

func norm(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func day(s string) (time.Time, bool) {
	if len(s) < 10 {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", s[:10])
	return t, err == nil
}

// Build calcule le rapprochement (sans écrire).
func Build(old []Old, nu []tmdb.Episode) *Plan {
	p := &Plan{TotalNew: len(nu)}
	used := map[int]bool{} // index TMDB déjà pris
	byDate := map[string][]int{}
	for i, e := range nu {
		if len(e.AirDate) >= 10 {
			k := regular(e.Season) + e.AirDate[:10]
			byDate[k] = append(byDate[k], i)
		}
	}
	res := make([]Match, len(old))
	for i, o := range old {
		res[i] = Match{Old: o}
	}
	free := func(date string) []int {
		var out []int
		for _, i := range byDate[date] {
			if !used[i] {
				out = append(out, i)
			}
		}
		return out
	}
	assign := func(oi, ni int, method string) {
		used[ni] = true
		e := nu[ni]
		res[oi].New, res[oi].Method = &e, method
	}
	// passe 0 : même identifiant TMDB (changement de découpage) ; un spécial peut alors devenir un épisode normal
	ids := make(map[int64]int, len(nu))
	for j, e := range nu {
		if e.ID > 0 {
			ids[-int64(e.ID)] = j
		}
	}
	for i, o := range old {
		if j, ok := ids[o.Src]; ok && o.Src < 0 && !used[j] {
			assign(i, j, "identifiant")
		}
	}
	// passe 1 : date exacte
	groups := map[string][]int{}
	for i, o := range old {
		if res[i].New == nil && len(o.AirDate) >= 10 {
			k := regular(o.Season) + o.AirDate[:10]
			groups[k] = append(groups[k], i)
		}
	}
	dates := make([]string, 0, len(groups))
	for d := range groups {
		dates = append(dates, d)
	}
	sort.Strings(dates)
	for _, d := range dates {
		olds, cands := groups[d], free(d)
		sort.Slice(olds, func(a, b int) bool {
			x, y := old[olds[a]], old[olds[b]]
			return x.Season*10000+x.Number < y.Season*10000+y.Number
		})
		sort.Slice(cands, func(a, b int) bool {
			return nu[cands[a]].Season*10000+nu[cands[a]].Number < nu[cands[b]].Season*10000+nu[cands[b]].Number
		})
		switch {
		case len(olds) == 1 && len(cands) == 1:
			assign(olds[0], cands[0], "date")
		case len(olds) == len(cands) && len(olds) > 1:
			// plusieurs épisodes le même jour : titres d'abord, sinon ordre
			left := map[int]bool{}
			for _, c := range cands {
				left[c] = true
			}
			var rest []int
			for _, oi := range olds {
				hit := -1
				for c := range left {
					if norm(old[oi].Title) != "" && norm(old[oi].Title) == norm(nu[c].Title) {
						hit = c
					}
				}
				if hit >= 0 {
					assign(oi, hit, "titre")
					delete(left, hit)
				} else {
					rest = append(rest, oi)
				}
			}
			var rc []int
			for _, c := range cands {
				if left[c] {
					rc = append(rc, c)
				}
			}
			for k := range rest {
				assign(rest[k], rc[k], "ordre")
			}
		default:
			// autant d'épisodes ce jour-là d'un côté que de l'autre : non. Le titre identique décide, avant que la passe
			// ±1 jour ne donne à l'un l'épisode du lendemain qui revient à l'autre.
			for _, oi := range olds {
				for _, c := range cands {
					if !used[c] && norm(old[oi].Title) != "" && norm(old[oi].Title) == norm(nu[c].Title) {
						assign(oi, c, "titre")
						break
					}
				}
			}
		}
	}
	// passe 2 : ±1 jour (fuseaux horaires), uniquement si le candidat est unique
	for i, o := range old {
		if res[i].New != nil {
			continue
		}
		t, ok := day(o.AirDate)
		if !ok {
			continue
		}
		var c []int
		for _, dd := range []int{-1, 1} {
			c = append(c, free(regular(o.Season)+t.AddDate(0, 0, dd).Format("2006-01-02"))...)
		}
		for _, j := range c { // le même numéro d'abord
			if nu[j].Season == o.Season && nu[j].Number == o.Number {
				c = []int{j}
				break
			}
		}
		if len(c) == 1 {
			assign(i, c[0], "date±1")
		}
	}
	// passe 3 : même (saison, numéro) et même titre
	for i, o := range old {
		if res[i].New != nil || norm(o.Title) == "" {
			continue
		}
		for j, e := range nu {
			if !used[j] && e.Season == o.Season && e.Number == o.Number && norm(e.Title) == norm(o.Title) {
				assign(i, j, "titre")
				break
			}
		}
	}
	// passe 4 (animes) : même numéro absolu
	byAbs := map[int]int{}
	for j, a := range absolutes(nu) {
		byAbs[a] = j
	}
	for i, o := range old {
		if j, ok := byAbs[o.Absolute]; ok && o.Season > 0 && res[i].New == nil && !used[j] {
			assign(i, j, "absolu")
		}
	}
	// passe 5 : titre identique et unique des deux côtés
	titles := map[string][]int{}
	for j, e := range nu {
		if k := norm(e.Title); !used[j] && e.Season > 0 && len(k) >= 6 {
			titles[k] = append(titles[k], j)
		}
	}
	mine := map[string][]int{}
	for i, o := range old {
		if res[i].New == nil && o.Season > 0 {
			mine[norm(o.Title)] = append(mine[norm(o.Title)], i)
		}
	}
	for k, c := range titles {
		if len(c) == 1 && len(mine[k]) == 1 {
			assign(mine[k][0], c[0], "titre")
		}
	}
	p.Matches = res
	for _, m := range res {
		if m.Old.Season > 0 && (m.New == nil || m.New.Season != m.Old.Season || m.New.Number != m.Old.Number) {
			p.Moves++
		}
		if m.Old.FileSrc != 0 {
			p.WithFiles++
			if m.New == nil {
				p.Blocking = append(p.Blocking, fmt.Sprintf("S%02dE%02d (%s) a un fichier mais aucun équivalent TMDB", m.Old.Season, m.Old.Number, m.Old.Title))
			}
		}
	}
	for j := range nu {
		if !used[j] {
			p.NewOnly++
		}
	}
	return p
}

func loadOld(db *sql.DB, mediaID int64) ([]Old, error) {
	rows, err := db.Query(`SELECT id, src_id, season, number, title, air_date, monitored, file_src_id, absolute FROM episode WHERE media_id=? ORDER BY season, number`, mediaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Old
	for rows.Next() {
		var o Old
		var mon int
		if rows.Scan(&o.ID, &o.Src, &o.Season, &o.Number, &o.Title, &o.AirDate, &mon, &o.FileSrc, &o.Absolute) == nil {
			o.Monitored = mon != 0
			out = append(out, o)
		}
	}
	return out, nil
}

// Preview charge les épisodes actuels et calcule le plan.
func Preview(db *sql.DB, mediaID int64, nu []tmdb.Episode) (*Plan, error) {
	old, err := loadOld(db, mediaID)
	if err != nil {
		return nil, err
	}
	return Build(old, nu), nil
}

// Apply remplace les épisodes de la série par ceux de TMDB, en gardant les fichiers rattachés. Tout ou rien.
func Apply(db *sql.DB, mediaID int64, nu []tmdb.Episode) (*Plan, error) {
	return apply(db, mediaID, nu, func(tx *sql.Tx, p *Plan) error {
		if err := SaveAmbiguous(tx, mediaID, p, nu); err != nil {
			return err
		}
		return saveAliases(tx, mediaID, p, nu)
	})
}

// apply : Apply, puis finish dans la même transaction.
func apply(db *sql.DB, mediaID int64, nu []tmdb.Episode, finish func(*sql.Tx, *Plan) error) (*Plan, error) {
	var kind, stype string
	var monitored int
	if err := db.QueryRow(`SELECT kind, series_type, monitored FROM media WHERE id=?`, mediaID).Scan(&kind, &stype, &monitored); err != nil || kind != "series" {
		return nil, errors.New("série introuvable")
	}
	var active int
	_ = db.QueryRow(`SELECT COUNT(*) FROM download d JOIN media m ON m.kind=d.kind AND m.src_id=d.media_src_id
		WHERE m.id=? AND d.state IN ('grabbed','downloading','completed','quarantine')`, mediaID).Scan(&active)
	plan, err := Preview(db, mediaID, nu)
	if err != nil {
		return nil, err
	}
	// un téléchargement lancé avec les anciens numéros ne doit pas être importé avec les nouveaux
	if active > 0 && plan.Moves > 0 {
		return plan, ErrBusy
	}
	if len(plan.Blocking) > 0 {
		return plan, fmt.Errorf("%d fichier(s) ne peuvent pas être rattachés : migration refusée", len(plan.Blocking))
	}
	// deux anciens épisodes avec fichiers différents ne peuvent pas tomber sur le même nouvel épisode (garanti par Build) ;
	// des épisodes partageant un même fichier doivent rester ensemble
	fileTo := map[int64]map[[2]int]bool{}
	for _, m := range plan.Matches {
		if m.Old.FileSrc != 0 && m.New != nil {
			if fileTo[m.Old.FileSrc] == nil {
				fileTo[m.Old.FileSrc] = map[[2]int]bool{}
			}
			fileTo[m.Old.FileSrc][[2]int{m.New.Season, m.New.Number}] = true
		}
	}
	newFile := map[int]int64{} // index TMDB → fichier
	newMon := map[int]bool{}   // index TMDB → surveillé
	newAbs := map[int]int{}    // index TMDB → numéro absolu conservé
	takenAbs := map[int]bool{}
	seasonSeen, seasonMon := map[int]bool{}, map[int]bool{}
	idx := map[[2]int]int{}
	for j, e := range nu {
		idx[[2]int{e.Season, e.Number}] = j
	}
	for _, m := range plan.Matches {
		if m.New == nil {
			continue
		}
		j := idx[[2]int{m.New.Season, m.New.Number}]
		if m.Old.Season > 0 || m.New.Season == 0 { // un spécial devenu épisode normal est suivi comme le reste de sa saison
			newMon[j] = m.Old.Monitored
			seasonSeen[m.New.Season] = true
			seasonMon[m.New.Season] = seasonMon[m.New.Season] || m.Old.Monitored
		}
		if m.Old.Absolute > 0 && m.New.Season > 0 {
			newAbs[j], takenAbs[m.Old.Absolute] = m.Old.Absolute, true
		}
		if m.Old.FileSrc != 0 {
			newFile[j] = m.Old.FileSrc
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM episode WHERE media_id=?`, mediaID); err != nil {
		return nil, err
	}
	computed := absolutes(nu)
	for j, e := range nu {
		a := 0
		if stype == "anime" && e.Season > 0 {
			if a = newAbs[j]; a == 0 && !takenAbs[computed[j]] {
				a = computed[j]
			}
		}
		// nouvel épisode : jamais suivi s'il est spécial ; sinon comme le reste de sa saison
		mon := monitored != 0 && e.Season > 0 && (!seasonSeen[e.Season] || seasonMon[e.Season])
		if v, ok := newMon[j]; ok {
			mon = v
		}
		if _, err := tx.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,file_src_id,runtime,absolute) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			mediaID, -e.ID, e.Season, e.Number, e.Title, e.AirDate, b2i(mon), newFile[j], e.Runtime, a); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO setting(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		fmt.Sprintf("numbering.tmdb.%d", mediaID), time.Now().UTC().Format(time.RFC3339)); err != nil {
		return nil, err
	}
	if err := finish(tx, plan); err != nil {
		return nil, err
	}
	return plan, tx.Commit()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
