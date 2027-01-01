package importer

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"mediahub/internal/naming"
	"mediahub/internal/parser"
)

// EpisodeRef désigne un épisode de la table de mediahub.
type EpisodeRef struct {
	Season, Number, Absolute int
	Title                    string
}

type EpisodeInput struct {
	Progress    func(done, total int) // avancement de la mise en place ; peut être nil
	ContentPath string
	SeriesDir   string                                      // dossier de la série (chemin enregistré, jamais recalculé)
	Wanted      []EpisodeRef                                // épisodes visés par le téléchargement
	Known       func(season, number int) (EpisodeRef, bool) // table des épisodes de la série
	KnownAbs    func(absolute int) (EpisodeRef, bool)       // idem par numéro absolu (animes) ; peut être nil
	// Renumber traduit la numérotation d'un fichier (saison, numéros, numéros absolus) vers celle de la bibliothèque,
	// pour un arc nommé ; ok=false : le nom est lu tel quel. Peut être nil.
	Renumber func(season int, eps, abs []int) (int, []int, bool)
	// RenumberName : la même traduction, choisie d'après le nom du fichier (pack au nom ordinaire dont les fichiers portent
	// le titre d'une saison) ; nil ou résultat nil : rien de propre à ce nom.
	RenumberName func(name string) func(season int, eps, abs []int) (int, []int, bool)
	Series       naming.Series
	Naming       naming.Config
	KeepNames    bool                                      // les épisodes ne sont pas renommés (réglage « Renommer les épisodes » décoché)
	File         naming.File                               // qualité, groupe, formats ; Extension, SceneName et MediaInfo sont remplis par fichier
	MediaInfo    func(path, scene string) naming.MediaInfo // nil : pas de relevé
	Existing     map[[2]int][]string                       // fichiers actuels par (saison, épisode), chemins absolus
	// Covers : épisodes rattachés à chaque fichier actuel (chemin absolu). Un fichier qui porte aussi un épisode que
	// l'import ne fournit pas est gardé. Peut être nil.
	Covers     map[string][][2]int
	StagingDir string
	MinBytes   int64
	DryRun     bool
	// SkipUnknown : les vidéos impossibles à rattacher sont laissées de côté au lieu de mettre tout le téléchargement en quarantaine.
	SkipUnknown bool
	// Manual : correspondances choisies à la main (nom du fichier vers {saison, épisode}) ; les autres vidéos sont laissées.
	Manual map[string][][2]int
	// SameName dit si le nouveau doit remplacer le fichier en place qui porte le même nom (nil : quarantaine).
	SameName func(old string) bool
	// Keep dit si cette vidéo doit être laissée : un des épisodes qu'elle porte a déjà un meilleur fichier. Peut être nil.
	Keep func(path string, eps []EpisodeRef) bool
	// Settled dit si cet épisode, visé au départ, a été retiré de Wanted parce que son fichier en place reste. Peut être nil.
	Settled func(season, number int) bool
}

// Placement : un fichier vidéo importé (ou à importer) et les épisodes qu'il couvre.
type Placement struct {
	Src, Dest string
	Episodes  []EpisodeRef
	Linked    bool
	Over      bool // remplace un fichier de même nom
	Already   bool
	Subs      []string
	Replaced  []string // anciens fichiers supprimés (ou à supprimer, en simulation)
}

type EpisodeResult struct {
	Placed  []Placement
	Skipped []string // vidéos du téléchargement qui ne concernent aucun épisode visé
}

func stem(name string) string { return strings.TrimSuffix(name, filepath.Ext(name)) }

var seasonDash = regexp.MustCompile(`(?i)\bS(\d{1,2}) +- +(\d{1,4})(?:v\d)?\b([-~]E?\d+)?`)

// Identify dit à quels épisodes correspond un fichier, d'après son nom (ou la correspondance choisie à la main).
func Identify(in EpisodeInput, name string) (season int, numbers []int, err error) {
	if m := in.Manual[name]; len(m) > 0 {
		for _, e := range m {
			if e[0] != m[0][0] {
				return 0, nil, &ErrQuarantine{Reason: "fichier couvrant plusieurs saisons : " + name}
			}
			numbers = append(numbers, e[1])
		}
		return m[0][0], numbers, nil
	}
	info := parser.ParseEpisode(name)
	// « Titre S3 - 01 » : saison puis épisode, que la lecture générale prend pour un numéro absolu
	// Animes seulement, et pas pour une plage (« S1 - 01-02 ») ; la suite (dont la renumérotation) s'applique.
	if m := seasonDash.FindStringSubmatch(name); m != nil && m[3] == "" && in.Series.Anime && info != nil && len(info.EpisodeNumbers) == 0 {
		se, _ := strconv.Atoi(m[1])
		n, _ := strconv.Atoi(m[2])
		if _, ok := in.Known(se, n); ok {
			info.SeasonNumber, info.EpisodeNumbers, info.AbsoluteEpisodeNumbers, info.IsAbsoluteNumbering = se, []int{n}, nil, false
		}
	}
	if info != nil && !info.FullSeason {
		rens := []func(int, []int, []int) (int, []int, bool){nil, in.Renumber}
		if in.RenumberName != nil {
			rens[0] = in.RenumberName(name)
		}
		for _, ren := range rens {
			if ren == nil {
				continue
			}
			if s, eps, ok := ren(info.SeasonNumber, info.EpisodeNumbers, info.AbsoluteEpisodeNumbers); ok {
				info.SeasonNumber, info.EpisodeNumbers, info.AbsoluteEpisodeNumbers, info.IsAbsoluteNumbering = s, eps, nil, false
				break
			}
		}
	}
	if info != nil {
		compactAbsolute(in, name, info)
		absoluteAsFirstSeason(in, name, info)
	}
	switch {
	case info == nil:
		return 0, nil, &ErrQuarantine{Reason: "épisode non identifié : " + name}
	case (info.IsAbsoluteNumbering || len(info.AbsoluteEpisodeNumbers) > 0) && len(info.EpisodeNumbers) == 0 && !info.FullSeason:
		if in.KnownAbs == nil || !in.Series.Anime {
			return 0, nil, &ErrQuarantine{Reason: "numérotation absolue sur une série non anime : " + name}
		}
		var eps []EpisodeRef
		for _, a := range info.AbsoluteEpisodeNumbers {
			e, ok := in.KnownAbs(a)
			if !ok {
				return 0, nil, &ErrQuarantine{Reason: fmt.Sprintf("épisode absolu %d inconnu (%s)", a, name)}
			}
			eps = append(eps, e)
		}
		sort.Slice(eps, func(i, j int) bool { return eps[i].Absolute < eps[j].Absolute })
		if eps[0].Season != eps[len(eps)-1].Season {
			return 0, nil, &ErrQuarantine{Reason: "fichier couvrant plusieurs saisons : " + name}
		}
		for _, e := range eps {
			numbers = append(numbers, e.Number)
		}
		return eps[0].Season, numbers, nil
	case info.FullSeason || info.IsMultiSeason || info.IsDaily || len(info.EpisodeNumbers) == 0:
		return 0, nil, &ErrQuarantine{Reason: "fichier non rattachable à des épisodes précis : " + name}
	}
	season = info.SeasonNumber
	if season == 0 && !info.Special {
		seasons := map[int]bool{}
		for _, w := range in.Wanted {
			seasons[w.Season] = true
		}
		if len(seasons) == 1 {
			for s := range seasons {
				season = s
			}
		}
	}
	return season, info.EpisodeNumbers, nil
}

// absoluteAsFirstSeason : des animes longs numérotent « S01E1156 » un numéro absolu, rangé dans une saison bien plus
// loin. Quand la saison 1 n'a aucun de ces numéros et qu'ils existent tous en absolu, ils sont lus ainsi.
func absoluteAsFirstSeason(in EpisodeInput, name string, info *parser.EpisodeInfo) {
	// seulement si le nom écrit bien « S01 » : « Titre.175 », lu saison 1 épisode 75, n'est pas l'absolu 75
	if !in.Series.Anime || in.KnownAbs == nil || info.SeasonNumber != 1 || len(info.EpisodeNumbers) == 0 || !parser.ExplicitSeason(name) {
		return
	}
	for _, n := range info.EpisodeNumbers {
		if _, ok := in.Known(1, n); ok {
			return
		}
		if _, ok := in.KnownAbs(n); !ok {
			return
		}
	}
	info.AbsoluteEpisodeNumbers, info.EpisodeNumbers, info.IsAbsoluteNumbering = info.EpisodeNumbers, nil, true
}

// compactAbsolute : « Titre.175.mkv » d'un anime, lu saison 1 épisode 75, est le numéro absolu 175 quand il existe.
func compactAbsolute(in EpisodeInput, name string, info *parser.EpisodeInfo) {
	if !in.Series.Anime || in.KnownAbs == nil {
		return
	}
	if n := parser.CompactAbsolute(name, info); n > 0 {
		if _, ok := in.KnownAbs(n); ok {
			info.AbsoluteEpisodeNumbers, info.EpisodeNumbers, info.IsAbsoluteNumbering = []int{n}, nil, true
		}
	}
}

// planEpisodes identifie chaque vidéo et calcule sa destination. Toute ambiguïté renvoie *ErrQuarantine
// avant la moindre écriture.
func planEpisodes(in EpisodeInput, files []file) (*EpisodeResult, error) {
	kept := 0 // vidéos laissées : le fichier en place est au moins aussi bon
	wanted := map[[2]int]bool{}
	for _, w := range in.Wanted {
		wanted[[2]int{w.Season, w.Number}] = true
	}
	if bad := dangerous(files); bad != "" {
		return nil, &ErrQuarantine{Reason: "fichier exécutable dans le téléchargement : " + bad}
	}
	var vids []file
	hasArchive := false
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f.path))
		if ext == ".rar" || ext == ".zip" || ext == ".7z" {
			hasArchive = true
		}
		if !isSample(f.path) && f.size >= in.MinBytes && videoExtOf(f.path) != "" {
			vids = append(vids, f)
		}
	}
	if len(vids) == 0 {
		if hasArchive {
			return nil, &ErrQuarantine{Reason: "archive (.rar/.zip/.7z) non gérée"}
		}
		return nil, ErrNoVideo
	}
	res := &EpisodeResult{}
	covered := map[[2]int]string{}
	for _, v := range vids {
		name := filepath.Base(v.path)
		if in.Manual != nil && len(in.Manual[name]) == 0 {
			res.Skipped = append(res.Skipped, name)
			continue
		}
		season, numbers, err := Identify(in, name)
		if err != nil {
			return nil, err
		}
		var eps []EpisodeRef
		var unknown []int
		for _, n := range numbers {
			if e, ok := in.Known(season, n); ok {
				eps = append(eps, e)
			} else {
				unknown = append(unknown, n)
			}
		}
		sort.Slice(eps, func(i, j int) bool { return eps[i].Number < eps[j].Number })
		any := false
		for _, e := range eps {
			if wanted[[2]int{e.Season, e.Number}] {
				any = true
			}
		}
		if !any { // ne concerne aucun épisode visé (y compris un épisode inconnu d'un pack) : ignoré
			res.Skipped = append(res.Skipped, name)
			if in.Settled != nil && slices.ContainsFunc(eps, func(e EpisodeRef) bool { return in.Settled(e.Season, e.Number) }) {
				kept++
			}
			continue
		}
		if len(unknown) > 0 {
			return nil, &ErrQuarantine{Reason: fmt.Sprintf("épisode S%02dE%02d absent de la liste des épisodes (%s)", season, unknown[0], name)}
		}
		if in.Keep != nil && in.Keep(v.path, eps) {
			res.Skipped, kept = append(res.Skipped, name), kept+1
			continue
		}
		for _, e := range eps {
			k := [2]int{e.Season, e.Number}
			if other, dup := covered[k]; dup {
				return nil, &ErrQuarantine{Reason: fmt.Sprintf("S%02dE%02d fourni par deux fichiers (%s, %s)", e.Season, e.Number, other, name)}
			}
			covered[k] = name
		}
		if in.Series.Anime && strings.Contains(strings.ToLower(in.Naming.AnimeEpisodeFormat), "absolute") {
			for _, e := range eps {
				if e.Absolute == 0 {
					return nil, &ErrQuarantine{Reason: fmt.Sprintf("numéro absolu inconnu pour S%02dE%02d (%s)", e.Season, e.Number, name)}
				}
			}
		}
		f := in.File
		scene, ext := stemExt(v.path)
		f.Extension = strings.ToLower(ext)
		f.SceneName = scene
		if in.MediaInfo != nil {
			f.MediaInfo = in.MediaInfo(v.path, f.SceneName)
		}
		ne := make([]naming.Episode, len(eps))
		for i, e := range eps {
			ne[i] = naming.Episode{Season: e.Season, Number: e.Number, Absolute: e.Absolute, Title: e.Title}
		}
		rel, err := in.Naming.Build(in.Series, ne, f)
		if err != nil {
			return nil, fmt.Errorf("nommage de %s: %w", name, err)
		}
		if in.KeepNames { // « ne pas renommer » : nom de la release, dans le dossier de saison prévu
			rel = path.Dir(rel) + "/" + f.SceneName + f.Extension
		}
		p := Placement{Src: v.path, Dest: filepath.Join(in.SeriesDir, filepath.FromSlash(rel)), Episodes: eps}
		if dst, err := os.Stat(p.Dest); err == nil {
			src, _ := os.Stat(v.path)
			switch {
			case os.SameFile(src, dst):
				p.Already = true
			case in.SameName != nil && replaces(in, eps, p.Dest):
				if !in.SameName(p.Dest) { // le fichier en place est au moins aussi bon : cette vidéo est laissée
					res.Skipped, kept = append(res.Skipped, name), kept+1
					continue
				}
				p.Over = true
				p.Replaced = append(p.Replaced, p.Dest)
			default:
				return nil, &ErrQuarantine{Reason: "un fichier différent de même nom existe déjà : " + filepath.Base(p.Dest), SameName: true}
			}
		}
		seen := map[string]bool{}
		for _, e := range eps {
			for _, old := range in.Existing[[2]int{e.Season, e.Number}] {
				if old != p.Dest && !seen[old] {
					seen[old] = true
					p.Replaced = append(p.Replaced, old)
				}
			}
		}
		res.Placed = append(res.Placed, p)
	}
	if len(res.Placed) == 0 && kept > 0 {
		return nil, ErrKept
	}
	if len(res.Placed) == 0 {
		return nil, &ErrQuarantine{Reason: "aucune vidéo du téléchargement ne correspond aux épisodes demandés"}
	}
	// un ancien fichier multi-épisodes dont un épisode n'est pas fourni n'est pas remplacé : il reste
	for i := range res.Placed {
		p := &res.Placed[i]
		p.Replaced = slices.DeleteFunc(p.Replaced, func(old string) bool {
			return slices.ContainsFunc(in.Covers[old], func(k [2]int) bool { _, ok := covered[k]; return !ok })
		})
	}
	return res, nil
}

// replaces : dest est le fichier actuel d'un de ces épisodes.
func replaces(in EpisodeInput, eps []EpisodeRef, dest string) bool {
	for _, e := range eps {
		if slices.Contains(in.Existing[[2]int{e.Season, e.Number}], dest) {
			return true
		}
	}
	return false
}

// subtitleDest : un sous-titre suit sa vidéo (« Nom.fr.srt » → « <nouveau nom>.fr.srt »).
func subtitleDest(srt, videoSrc, videoDest string, single bool) string {
	b := filepath.Base(srt)
	vb := stem(filepath.Base(videoSrc))
	if strings.HasPrefix(strings.ToLower(b), strings.ToLower(vb)) {
		return stem(videoDest) + b[len(vb):]
	}
	if single {
		return stem(videoDest) + ".srt"
	}
	return ""
}

// identified écarte les vidéos qui, à elles seules, mettraient le téléchargement en quarantaine. S'il n'en reste aucune,
// la première raison est renvoyée : ce n'est pas un téléchargement sans vidéo.
func identified(in EpisodeInput, files []file) (keep []file, ignored []string, err error) {
	var first error
	kept := 0
	for _, f := range files {
		if !isSample(f.path) && f.size >= in.MinBytes && videoExtOf(f.path) != "" {
			var q *ErrQuarantine
			if _, e := planEpisodes(in, []file{f}); errors.As(e, &q) {
				if first == nil {
					first = e
				}
				ignored = append(ignored, filepath.Base(f.path))
				continue
			}
			kept++
		}
		keep = append(keep, f)
	}
	if kept == 0 && first != nil {
		return nil, nil, first
	}
	return keep, ignored, nil
}

// ImportEpisodes importe les vidéos d'un téléchargement d'épisodes ou de saison. Planification complète
// avant toute écriture ; mêmes garanties que ImportMovie (hardlink, jamais d'écrasement, suppression des anciens après coup, idempotence).
func ImportEpisodes(in EpisodeInput) (*EpisodeResult, error) {
	if !in.DryRun {
		for _, olds := range in.Existing {
			recoverAside(olds)
		}
	}
	files, err := walk(in.ContentPath)
	if err != nil {
		return nil, fmt.Errorf("lecture du téléchargement: %w", err)
	}
	var ignored []string
	if in.SkipUnknown {
		files, ignored, err = identified(in, files)
		if err != nil {
			return nil, err
		}
	}
	res, err := planEpisodes(in, files)
	if res != nil {
		res.Skipped = append(res.Skipped, ignored...)
	}
	if err != nil {
		return nil, err
	}
	// tous les anciens sont mis de côté avant le premier import : un échec sur un seul fichier les rend tous
	var srcs, dests, replaced []string
	for _, p := range res.Placed {
		srcs, dests, replaced = append(srcs, p.Src), append(dests, p.Dest), append(replaced, p.Replaced...)
	}
	var olds oldFiles
	if !in.DryRun {
		if olds, err = setAside(replaced, srcs, dests); err != nil {
			return nil, fmt.Errorf("remplacement des anciens fichiers: %w", err)
		}
		defer olds.restore()
	}
	// les anciens de même nom sont écartés à part (une destination n'est jamais touchée par setAside)
	var over []string
	for _, p := range res.Placed {
		if p.Over {
			over = append(over, p.Dest)
		}
	}
	var under oldFiles
	done := false
	if !in.DryRun {
		if under, err = setAside(over, srcs, nil); err != nil {
			return nil, fmt.Errorf("remplacement des anciens fichiers: %w", err)
		}
		defer func() {
			if !done {
				under.discard()
			}
		}()
	}
	for i := range res.Placed {
		if in.Progress != nil {
			in.Progress(i, len(res.Placed))
		}
		p := &res.Placed[i]
		var srts []file
		for _, f := range files {
			if strings.ToLower(filepath.Ext(f.path)) == ".srt" && !isSample(f.path) {
				srts = append(srts, f)
			}
		}
		if in.DryRun {
			for _, s := range srts {
				if d := subtitleDest(s.path, p.Src, p.Dest, len(res.Placed) == 1); d != "" {
					p.Subs = append(p.Subs, d)
				}
			}
			continue
		}
		if !p.Already {
			if err := os.MkdirAll(filepath.Dir(p.Dest), 0o775); err != nil {
				return res, err
			}
			linked, err := place(p.Src, p.Dest, in.StagingDir)
			if err != nil {
				return res, err
			}
			p.Linked = linked
		}
		for _, s := range srts {
			d := subtitleDest(s.path, p.Src, p.Dest, len(res.Placed) == 1)
			if d == "" {
				continue
			}
			if _, err := os.Lstat(d); err == nil {
				continue
			}
			if _, err := place(s.path, d, in.StagingDir); err == nil {
				p.Subs = append(p.Subs, d)
			}
		}
	}
	if in.DryRun {
		return res, nil
	}
	// Remplacement seulement après la réussite de tous les imports.
	removed, err := append(olds, under...).remove(dests)
	if err != nil {
		return res, err
	}
	done = true
	for i := range res.Placed { // chaque fichier supprimé n'est compté qu'une fois
		p := &res.Placed[i]
		var gone []string
		for _, old := range p.Replaced {
			if j := slices.Index(removed, old); j >= 0 {
				gone, removed = append(gone, old), slices.Delete(removed, j, j+1)
			}
		}
		p.Replaced = gone
	}
	return res, nil
}
