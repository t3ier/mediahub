package grab

import (
	"encoding/json"
	"path"
	"slices"

	"mediahub/internal/decide"
	"mediahub/internal/observe"
)

// Rescore recalcule formats et score de tous les fichiers en place et des téléchargements en cours, après un
// changement de format ou de profil : sans cela, d'anciens scores seraient comparés à de nouveaux. Les pistes audio
// réelles ont ensuite le dernier mot. Renvoie le nombre de fichiers dont le score a changé.
func (s *Service) Rescore() (int, error) {
	env, err := observe.LoadEnv(s.DB)
	if err != nil {
		return 0, err
	}
	apps := map[string]*decide.App{"radarr": env.Radarr, "sonarr": env.Sonarr}
	type item struct {
		id                   int64
		kind, name, title    string
		raw                  string
		indexer              string
		profile, lang, score int
		download             bool
	}
	var items []item
	read := func(query string, download bool) error {
		rows, err := s.DB.Query(query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			it := item{download: download}
			var rel string
			if err := rows.Scan(&it.id, &it.kind, &it.name, &rel, &it.raw, &it.title, &it.profile, &it.lang, &it.score, &it.indexer); err != nil {
				return err
			}
			if it.name == "" {
				it.name = path.Base(rel)
			}
			items = append(items, it)
		}
		return rows.Err()
	}
	const media = `COALESCE(json_extract(m.raw,'$.title'),''), COALESCE(m.quality_profile_id,0), COALESCE(json_extract(m.raw,'$.originalLanguage.id'),0)`
	if err := read(`SELECT f.id, m.kind, COALESCE(f.scene_name,''), f.relative_path, COALESCE(f.raw,''), `+media+`, f.custom_format_score,
		COALESCE((SELECT indexer FROM download WHERE id=CASE WHEN f.src_id<=-1000 AND m.kind='series' THEN -f.src_id/1000 ELSE -f.src_id END),'')
		FROM media_file f JOIN media m ON m.id=f.media_id`, false); err != nil {
		return 0, err
	}
	if err := read(`SELECT d.id, m.kind, d.title, '', '', `+media+`, d.score, d.indexer FROM download d JOIN media m ON m.kind=d.kind AND m.src_id=d.media_src_id
		WHERE d.state IN ('grabbed','downloading','completed','quarantine')`, true); err != nil {
		return 0, err
	}
	changed := 0
	for _, it := range items {
		app := "radarr"
		if it.kind == "series" {
			app = "sonarr"
		}
		p := apps[app].Profiles[it.profile]
		if p == nil {
			continue
		}
		formats := apps[app].FileFormats(it.kind, it.name, it.title, it.lang, slices.Contains(env.MultiLang[it.indexer], 2), p)
		if formats == nil {
			formats = []int{}
		}
		score := p.Score(formats)
		if it.download {
			b, _ := json.Marshal(formats)
			if _, err := s.DB.Exec(`UPDATE download SET formats=?, score=? WHERE id=?`, string(b), score, it.id); err != nil {
				return changed, err
			}
			continue
		}
		var raw map[string]any
		if json.Unmarshal([]byte(it.raw), &raw) != nil {
			continue
		}
		objs := []any{}
		for _, n := range formats {
			objs = append(objs, map[string]any{"id": n})
		}
		raw["customFormats"] = objs
		b, err := json.Marshal(raw)
		if err != nil {
			return changed, err
		}
		if _, err := s.DB.Exec(`UPDATE media_file SET custom_format_score=?, raw=? WHERE id=?`, score, string(b), it.id); err != nil {
			return changed, err
		}
		if score != it.score {
			changed++
		}
	}
	_, err = s.CheckAudio(0, false)
	return changed, err
}
