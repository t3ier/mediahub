package grab

import (
	"slices"
	"testing"

	"mediahub/internal/mediainfo"
)

func TestAudioFormats(t *testing.T) {
	ids := map[string]int{fmtMulti: 1, fmtVF: 2, fmtVFF: 3, fmtSansFR: 5}
	id := func(n string) int { return ids[n] }
	for _, c := range []struct {
		nom, audio       string
		untagged, frOrig bool
		cur, want        []int
	}{
		{"annoncé MULTi, sans français", "ger/jpn", false, false, []int{1, 9}, []int{5, 9}},
		{"vrai MULTi", "fre/jpn", false, false, []int{1}, []int{1}},
		{"deux pistes, annoncé VF seule", "fre/eng", false, false, []int{2, 3}, []int{1, 3}},
		{"piste sans langue : on ne conclut rien", "jpn", true, false, []int{1}, []int{1}},
		{"aucune langue connue", "", false, false, []int{1}, []int{1}},
		{"français seul, œuvre étrangère", "fre", false, false, []int{1}, []int{2}},
		{"français seul, œuvre française", "fre", false, true, []int{1}, []int{1}},
	} {
		got := audioFormats(c.cur, mediainfo.Info{AudioLanguages: c.audio, AudioUntagged: c.untagged}, c.frOrig, true, id)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s : %v, attendu %v", c.nom, got, c.want)
		}
	}
}

func TestCheckAudio(t *testing.T) {
	e := newEnv(t, 1)
	for _, q := range []string{
		`UPDATE media SET quality_profile_id=1 WHERE id=1`,
		`INSERT INTO custom_format(app,src_id,name,raw) VALUES('radarr',1,'MULTi','{}')`,
		`INSERT INTO quality_profile(app,src_id,name,raw) VALUES('radarr',1,'VF','{"id":1,"items":[{"quality":{"id":3,"resolution":1080},"allowed":true}],"formatItems":[{"format":1,"score":2000},{"format":9,"score":50}]}')`,
		`INSERT INTO media_file(media_id,src_id,relative_path,size,quality,custom_format_score,media_info,added_at,raw) VALUES(1,-1,'f.mkv',1,'WEBDL-1080p',2050,'{"audioLanguages":"ger/jpn","audioUntagged":false}','x','{"quality":{},"customFormats":[{"id":1},{"id":9}]}')`,
	} {
		if _, err := e.st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	fixes, err := e.svc.CheckAudio(1, false)
	if err != nil || len(fixes) != 1 || fixes[0].NewScore != 50 {
		t.Fatalf("%v %+v", err, fixes)
	}
	if e.count(`SELECT COUNT(*) FROM media_file WHERE custom_format_score=50 AND raw LIKE '%"customFormats":[{"id":9}]%'`) != 1 {
		t.Fatal("fichier non corrigé")
	}
	if again, _ := e.svc.CheckAudio(1, false); len(again) != 0 {
		t.Fatal("un second contrôle ne doit rien changer")
	}
}
