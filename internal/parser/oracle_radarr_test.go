package parser

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

// radarrOracleRow complète oracleRow avec le modifier de qualité (propre à Radarr).
type radarrOracleRow struct {
	oracleRow
	Modifier string `json:"modifier"`
}

// TestOracleRadarr compare le port Radarr aux réponses de l'API /parse de Radarr 6.4.4.10685.
func TestOracleRadarr(t *testing.T) {
	rows := readOracleRadarr(t)
	var total, qOK, gOK, lOK int
	shown := map[string]int{}
	for _, r := range rows {
		if r.App != "radarr" || !r.Parsed {
			continue
		}
		p := ParseRadarr(r.Title)
		total++
		q := p.Quality
		if q.Source == r.Source && q.Resolution == r.Resolution && q.Modifier == r.Modifier {
			qOK++
		} else if shown["q"] < 8 {
			shown["q"]++
			t.Logf("QUALITÉ %q\n   attendu %s/%d/%s obtenu %s/%d/%s", r.Title, r.Source, r.Resolution, r.Modifier, q.Source, q.Resolution, q.Modifier)
		}
		if p.Group == r.Group {
			gOK++
		} else if shown["g"] < 8 {
			shown["g"]++
			t.Logf("GROUPE %q\n   attendu %q obtenu %q", r.Title, r.Group, p.Group)
		}
		if sameInts(p.Languages, r.Languages) {
			lOK++
		} else if shown["l"] < 8 {
			shown["l"]++
			t.Logf("LANGUES %q\n   attendu %v obtenu %v", r.Title, r.Languages, p.Languages)
		}
	}
	t.Logf("radarr: %d titres · qualité %d (%.1f%%) · groupe %d (%.1f%%) · langues %d (%.1f%%)",
		total, qOK, pct(qOK, total), gOK, pct(gOK, total), lOK, pct(lOK, total))
	if total == 0 {
		t.Skip("aucun titre radarr apparié dans l'oracle")
	}
	for name, ok := range map[string]int{"qualité": qOK, "groupe": gOK, "langues": lOK} {
		if ok != total {
			t.Errorf("%s : %d/%d identiques", name, ok, total)
		}
	}
}

func readOracleRadarr(t *testing.T) []radarrOracleRow {
	f, err := os.Open(oraclePath)
	if err != nil {
		t.Skipf("oracle privé absent (%v)", err)
	}
	defer f.Close()
	var rows []radarrOracleRow
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r radarrOracleRow
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Title != "" {
			rows = append(rows, r)
		}
	}
	return rows
}
