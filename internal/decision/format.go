// Package decision contient le moteur de décision : formats personnalisés, scores et upgrades.
//
// Les règles de correspondance reproduisent celles de Sonarr/Radarr (vérifiées contre leurs données) :
// au sein d'un format, les spécifications sont regroupées par type ; un groupe correspond si aucune
// spécification « required » n'échoue et si au moins une correspond ; le format correspond si tous
// les groupes correspondent. « negate » inverse le résultat d'une spécification.
package decision

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/dlclark/regexp2"
)

// Valeurs spéciales de langue.
const (
	LangAny      = -1
	LangOriginal = -2
)

// MatchTimeout borne chaque correspondance de regex (retour arrière catastrophique).
// Large pour la même raison que parser.Timeout : sous charge, un délai court faisait perdre des points à tort.
const MatchTimeout = 2 * time.Second

// Release décrit ce qui est connu d'une release (ou d'un fichier existant) pour évaluer les formats.
type Release struct {
	Title            string
	Filename         string // nom du fichier existant (vide pour une release RSS) : les formats « titre » le testent aussi
	Group            string // vide = inconnu
	Source           int    // identifiant propre à l'application (Sonarr et Radarr diffèrent)
	Resolution       int
	Modifier         int // Radarr uniquement
	Languages        []int
	OriginalLanguage int
}

type spec struct {
	impl     string
	negate   bool
	required bool
	re       *regexp2.Regexp
	value    int
	except   bool
}

// Format est un format personnalisé compilé.
type Format struct {
	ID    int
	Name  string
	specs []spec
}

type rawSpec struct {
	Implementation string `json:"implementation"`
	Negate         bool   `json:"negate"`
	Required       bool   `json:"required"`
	Fields         []struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
	} `json:"fields"`
}

// ParseFormat compile un format depuis son JSON (celui de l'API de Sonarr/Radarr).
func ParseFormat(raw []byte) (*Format, error) {
	var in struct {
		ID             int       `json:"id"`
		Name           string    `json:"name"`
		Specifications []rawSpec `json:"specifications"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	f := &Format{ID: in.ID, Name: in.Name}
	for _, rs := range in.Specifications {
		s := spec{impl: rs.Implementation, negate: rs.Negate, required: rs.Required}
		for _, fl := range rs.Fields {
			switch fl.Name {
			case "value":
				switch rs.Implementation {
				case "ReleaseTitleSpecification", "ReleaseGroupSpecification":
					var pat string
					if err := json.Unmarshal(fl.Value, &pat); err != nil {
						return nil, fmt.Errorf("format %q: motif illisible: %w", in.Name, err)
					}
					re, err := regexp2.Compile(pat, regexp2.IgnoreCase)
					if err != nil {
						return nil, fmt.Errorf("format %q: regex invalide: %w", in.Name, err)
					}
					re.MatchTimeout = MatchTimeout
					s.re = re
				case "LanguageSpecification", "SourceSpecification", "ResolutionSpecification", "QualityModifierSpecification":
					var n int
					if err := json.Unmarshal(fl.Value, &n); err != nil {
						return nil, fmt.Errorf("format %q: valeur illisible: %w", in.Name, err)
					}
					s.value = n
				default:
					return nil, fmt.Errorf("format %q: type de spécification non géré: %s", in.Name, rs.Implementation)
				}
			case "exceptLanguage":
				_ = json.Unmarshal(fl.Value, &s.except)
			}
		}
		f.specs = append(f.specs, s)
	}
	return f, nil
}

// Stats compte les incidents de correspondance (timeouts de regex).
type Stats struct{ Timeouts int }

func (s *spec) satisfied(r Release, st *Stats) bool {
	var m bool
	switch s.impl {
	case "ReleaseTitleSpecification":
		m = s.regex(r.Title, st) || (r.Filename != "" && s.regex(r.Filename, st))
	case "ReleaseGroupSpecification":
		m = r.Group != "" && s.regex(r.Group, st)
	case "LanguageSpecification":
		want := s.value
		if want == LangOriginal {
			want = r.OriginalLanguage
		}
		for _, l := range r.Languages {
			if l == want {
				m = true
			}
		}
		if s.except {
			m = !m
		}
	case "SourceSpecification":
		m = r.Source == s.value
	case "ResolutionSpecification":
		m = r.Resolution == s.value
	case "QualityModifierSpecification":
		m = r.Modifier == s.value
	}
	return m != s.negate
}

func (s *spec) regex(v string, st *Stats) bool {
	ok, err := s.re.MatchString(v)
	if err != nil {
		if st != nil {
			st.Timeouts++
		}
		return false
	}
	return ok
}

// Matches indique si la release correspond au format.
func (f *Format) Matches(r Release, st *Stats) bool {
	type group struct{ requiredFailed, anyMatched bool }
	groups := map[string]*group{}
	var order []string
	for i := range f.specs {
		s := &f.specs[i]
		g, ok := groups[s.impl]
		if !ok {
			g = &group{}
			groups[s.impl] = g
			order = append(order, s.impl)
		}
		if s.satisfied(r, st) {
			g.anyMatched = true
		} else if s.required {
			g.requiredFailed = true
		}
	}
	if len(order) == 0 {
		return false
	}
	for _, k := range order {
		if g := groups[k]; g.requiredFailed || !g.anyMatched {
			return false
		}
	}
	return true
}

// Engine évalue un ensemble de formats.
type Engine struct {
	Formats []*Format
	Stats   Stats
}

// NewEngine compile les formats donnés (JSON de l'API).
func NewEngine(raws [][]byte) (*Engine, error) {
	e := &Engine{}
	for _, raw := range raws {
		f, err := ParseFormat(raw)
		if err != nil {
			return nil, err
		}
		e.Formats = append(e.Formats, f)
	}
	return e, nil
}

// Matching renvoie les identifiants des formats qui correspondent à la release.
func (e *Engine) Matching(r Release) []int {
	var ids []int
	for _, f := range e.Formats {
		if f.Matches(r, &e.Stats) {
			ids = append(ids, f.ID)
		}
	}
	return ids
}
