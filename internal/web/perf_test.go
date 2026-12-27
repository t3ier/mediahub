package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Chaque client HTTP sortant a un délai (règle de la charte : aucun appel sans timeout).
func TestChaqueClientHTTPAUnDelai(t *testing.T) {
	re := regexp.MustCompile(`http\.Client\{[^}]*\}`)
	root := filepath.Join("..", "..")
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, _ := os.ReadFile(p)
		for _, m := range re.FindAllString(string(b), -1) {
			if !strings.Contains(m, "Timeout") {
				t.Errorf("%s : client HTTP sans Timeout : %s", p, m)
			}
		}
		if strings.Contains(string(b), "http.DefaultClient") || regexp.MustCompile(`\bhttp\.(Get|Post)\(`).MatchString(string(b)) {
			t.Errorf("%s : client HTTP par défaut (sans délai)", p)
		}
		return nil
	})
}
