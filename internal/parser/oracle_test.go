package parser

import (
	"bufio"
	"encoding/json"
	"os"
	"sort"
	"testing"
)

// Réponses de l'API /parse de Sonarr/Radarr (privé, absent du dépôt : test ignoré).
const oraclePath = "../../testdata/private/oracle.jsonl"

type oracleRow struct {
	App        string `json:"app"`
	Title      string `json:"title"`
	Matched    bool   `json:"matched"`
	Parsed     bool   `json:"parsed"`
	Source     string `json:"source"`
	Resolution int    `json:"resolution"`
	Group      string `json:"group"`
	Languages  []int  `json:"languages"`
}

func readOracle(t *testing.T) []oracleRow {
	f, err := os.Open(oraclePath)
	if err != nil {
		t.Skipf("oracle privé absent (%v)", err)
	}
	defer f.Close()
	var rows []oracleRow
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r oracleRow
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Title != "" {
			rows = append(rows, r)
		}
	}
	return rows
}

func sameInts(a, b []int) bool {
	x, y := append([]int(nil), a...), append([]int(nil), b...)
	sort.Ints(x)
	sort.Ints(y)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

func TestOracleSonarr(t *testing.T) {
	var total, qOK, gOK, lOK int
	shown := map[string]int{}
	for _, r := range readOracle(t) {
		if r.App != "sonarr" || !r.Parsed {
			continue
		}
		p := Parse(r.Title)
		total++
		if p.Quality.Source == r.Source && p.Quality.Resolution == r.Resolution {
			qOK++
		} else if shown["q"] < 6 {
			shown["q"]++
			t.Logf("QUALITÉ %q\n   attendu %s/%d obtenu %s/%d", r.Title, r.Source, r.Resolution, p.Quality.Source, p.Quality.Resolution)
		}
		if p.Group == r.Group {
			gOK++
		} else if shown["g"] < 6 {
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
	if qOK != total || gOK != total || lOK != total {
		t.Errorf("écarts: qualité %d, groupe %d, langues %d sur %d titres", qOK, gOK, lOK, total)
	}
	t.Logf("sonarr: %d titres · qualité %d (%.1f%%) · groupe %d (%.1f%%) · langues %d (%.1f%%)",
		total, qOK, pct(qOK, total), gOK, pct(gOK, total), lOK, pct(lOK, total))
}

func pct(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}
