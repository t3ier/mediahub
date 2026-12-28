package grab

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"mediahub/internal/decision"
	"mediahub/internal/mediainfo"
)

// Noms des formats qui annoncent une langue audio.
const (
	fmtMulti  = "MULTi"
	fmtVF     = "VF seule (sans VO)"
	fmtVFF    = "VFF (français de France)"
	fmtVFQ    = "VFQ (français québécois)"
	fmtSansFR = "Sans audio français"
	fmtVOSTFR = "VOSTFR"
	fmtNoSub  = "Ni français ni VOSTFR"
)

// AudioFix est la correction d'un fichier dont les pistes audio contredisent ce que son titre annonçait.
type AudioFix struct {
	ID               int64
	Path, Audio      string
	Score, NewScore  int
	Formats, NewFmts []int
}

// audioFormats corrige les formats de langue d'après les pistes réelles. Une piste sans langue connue ne permet pas
// d'affirmer qu'il n'y a pas de français. Les sous-titres ne comptent pas : ils peuvent être incrustés à l'image.
// id renvoie l'identifiant d'un format (0 : absent) ; sansFR vaut vrai si le profil pénalise l'absence de français.
// vo : langue d'origine exigée pour parler de MULTi (« jpn » : un anime n'est MULTi qu'avec le français et le japonais).
func audioFormats(formats []int, info mediainfo.Info, frenchOriginal, sansFR bool, id func(string) int, vo ...string) []int {
	var french, other bool
	for _, l := range strings.Split(info.AudioLanguages, "/") {
		switch l {
		case "":
		case "fre", "fra":
			french = true
		case "und", "mis", "mul", "zxx":
			info.AudioUntagged = true
		default:
			other = true
		}
	}
	out := slices.Clone(formats)
	del := func(names ...string) {
		for _, n := range names {
			out = slices.DeleteFunc(out, func(f int) bool { return f == id(n) })
		}
	}
	add := func(n string) {
		if f := id(n); f != 0 && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	switch {
	case !french && (!other || info.AudioUntagged): // rien de sûr
	case !french:
		del(fmtMulti, fmtVF, fmtVFF, fmtVFQ)
		if sansFR {
			add(fmtSansFR)
		}
	case other && len(vo) == 1 && vo[0] != "" && !info.AudioUntagged && !strings.Contains(info.AudioLanguages, vo[0]):
		del(fmtSansFR, fmtNoSub, fmtMulti) // français et une autre langue que l'originale : le bonus MULTi ne s'applique pas
		add(fmtVF)
	case other:
		del(fmtVF, fmtSansFR, fmtNoSub)
		add(fmtMulti)
	default: // français seul
		del(fmtSansFR, fmtNoSub)
		// pour une œuvre française, le français seul est sa version originale : MULTi n'y enlève rien
		if !frenchOriginal && !info.AudioUntagged && slices.Contains(out, id(fmtMulti)) {
			del(fmtMulti)
			add(fmtVF)
		}
	}
	sort.Ints(out)
	return out
}

// vostfr : un anime qui perd MULTi faute de piste française mais porte des sous-titres français est un VOSTFR.
func vostfr(next, cur []int, subs, vo string, id func(string) int) []int {
	multi, v := id(fmtMulti), id(fmtVOSTFR)
	if vo != "jpn" || v == 0 || !slices.Contains(cur, multi) || slices.Contains(next, multi) || slices.Contains(next, id(fmtVF)) || slices.Contains(next, v) ||
		!strings.Contains(subs, "fre") && !strings.Contains(subs, "fra") {
		return next
	}
	next = append(slices.DeleteFunc(next, func(f int) bool { return f == id(fmtNoSub) }), v)
	sort.Ints(next)
	return next
}

// CheckAudio relit les pistes audio des fichiers d'un média (0 : de tous) et corrige formats et score quand elles
// contredisent ce qui est enregistré. dryRun : rend la liste sans rien écrire.
func (s *Service) CheckAudio(mediaID int64, dryRun bool) ([]AudioFix, error) {
	type file struct {
		id, media, src                    int64
		kind, rel, path, scene, info, raw string
		media_, profile, score            int
		original                          string
	}
	var files []file
	rows, err := s.DB.Query(`SELECT f.id, f.media_id, f.src_id, m.kind, f.relative_path, m.path, COALESCE(f.scene_name,''), COALESCE(f.media_info,''), COALESCE(f.raw,''),
		m.src_id, COALESCE(m.quality_profile_id,0), f.custom_format_score, COALESCE(json_extract(m.raw,'$.originalLanguage.name'),'')
		FROM media_file f JOIN media m ON m.id=f.media_id WHERE ?=0 OR m.id=?`, mediaID, mediaID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f file
		if err := rows.Scan(&f.id, &f.media, &f.src, &f.kind, &f.rel, &f.path, &f.scene, &f.info, &f.raw, &f.media_, &f.profile, &f.score, &f.original); err != nil {
			rows.Close()
			return nil, err
		}
		files = append(files, f)
	}
	rows.Close()
	ids := map[string]int{} // « app/nom » -> identifiant du format
	rows, err = s.DB.Query(`SELECT app, src_id, name FROM custom_format`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var app, name string
		var id int
		if rows.Scan(&app, &id, &name) == nil {
			ids[app+"/"+name] = id
		}
	}
	rows.Close()
	profiles := map[string]map[int]*decision.Profile{}
	rows, err = s.DB.Query(`SELECT app, raw FROM quality_profile`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var app string
		var raw []byte
		if rows.Scan(&app, &raw) == nil {
			if p, err := decision.ParseProfile(raw); err == nil {
				if profiles[app] == nil {
					profiles[app] = map[int]*decision.Profile{}
				}
				profiles[app][p.ID] = p
			}
		}
	}
	rows.Close()

	var out []AudioFix
	for _, f := range files {
		app := "radarr"
		if f.kind == "series" {
			app = "sonarr"
		}
		p := profiles[app][f.profile]
		var raw map[string]any
		if p == nil || json.Unmarshal([]byte(f.raw), &raw) != nil {
			continue
		}
		var cur []int
		list, _ := raw["customFormats"].([]any)
		for _, x := range list {
			if o, ok := x.(map[string]any); ok {
				if n, ok := o["id"].(float64); ok {
					cur = append(cur, int(n))
				}
			}
		}
		sort.Ints(cur)
		var info mediainfo.Info
		var stored map[string]any
		_ = json.Unmarshal([]byte(f.info), &stored)
		info.AudioLanguages, _ = stored["audioLanguages"].(string)
		info.AudioUntagged, _ = stored["audioUntagged"].(bool)
		_, checked := stored["audioUntagged"]
		id := func(n string) int { return ids[app+"/"+n] }
		sansFR := id(fmtSansFR) != 0 && p.Score([]int{id(fmtSansFR)}) != 0
		french := f.original == "French"
		vo := ""
		// profil d'anime (il note le VOSTFR) : MULTi veut dire français et japonais ; ailleurs, français et une autre langue suffisent
		if f.original == "Japanese" && p.Score([]int{id(fmtVOSTFR)}) > 0 {
			vo = "jpn"
		}
		subs, _ := stored["subtitles"].(string)
		next := vostfr(audioFormats(cur, info, french, sansFR, id, vo), cur, subs, vo, id)
		// un relevé ancien ne signalait pas les pistes sans langue, ou il n'y en a pas : relire le fichier avant d'agir
		if s.Probe != nil && (info.AudioLanguages == "" || !checked && !slices.Equal(next, cur)) {
			fresh, err := s.Probe(f.path+"/"+f.rel, f.scene)
			if err != nil || fresh == nil {
				continue
			}
			info = *fresh
			next = vostfr(audioFormats(cur, info, french, sansFR, id, vo), cur, info.Subtitles, vo, id)
			if !dryRun {
				_, _ = s.DB.Exec(`UPDATE media_file SET media_info=? WHERE id=?`, infoJSON(fresh), f.id)
			}
		}
		if slices.Equal(next, cur) {
			continue
		}
		score := p.Score(next)
		out = append(out, AudioFix{ID: f.id, Path: f.rel, Audio: info.AudioLanguages, Score: f.score, NewScore: score, Formats: cur, NewFmts: next})
		if dryRun {
			continue
		}
		objs := []any{}
		for _, n := range next {
			objs = append(objs, map[string]any{"id": n})
		}
		raw["customFormats"] = objs
		b, err := json.Marshal(raw)
		if err != nil {
			return out, err
		}
		if _, err := s.DB.Exec(`UPDATE media_file SET custom_format_score=?, raw=? WHERE id=?`, score, string(b), f.id); err != nil {
			return out, err
		}
		// le téléchargement d'origine porte le même faux score : il écarterait un vrai MULTi encore en cours
		if f.src < 0 {
			dl := -f.src
			if f.kind == "series" {
				dl = -f.src / 1000
			}
			_, _ = s.DB.Exec(`UPDATE download SET score=MIN(score,?) WHERE id=?`, score, dl)
		}
	}
	return out, nil
}

func (s *Service) checkAudio(mediaID int64) {
	fixes, err := s.CheckAudio(mediaID, false)
	if err != nil {
		s.log().Warn("contrôle des pistes audio", "erreur", err)
	}
	for _, f := range fixes {
		s.log().Info("pistes audio : formats corrigés", "fichier", f.Path, "audio", f.Audio, "score", f.NewScore, "avant", f.Score)
	}
}
