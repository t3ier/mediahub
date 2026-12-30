// Package langue réunit ce que l'interface et les notifications savent des langues : nom, codes des pistes et drapeau.
package langue

import "strings"

// une langue : son nom, le pays de son drapeau (ISO 3166, ou une région : dessin seulement) et ses codes ISO 639.
var table = []struct{ nom, pays, codes string }{
	{"Français", "fr", "fre fra fr frm"},
	{"Anglais", "gb", "eng en enm"},
	{"Japonais", "jp", "jpn ja"},
	{"Allemand", "de", "ger deu de gsw nds"},
	{"Espagnol", "es", "spa es"},
	{"Espagnol (Amérique latine)", "mx", ""},
	{"Italien", "it", "ita it"},
	{"Portugais", "pt", "por pt"},
	{"Portugais (Brésil)", "br", ""},
	{"Néerlandais", "nl", "dut nld nl"},
	{"Flamand", "be", "vls"},
	{"Russe", "ru", "rus ru"},
	{"Chinois", "cn", "chi zho zh cmn"},
	{"Cantonais", "hk", "yue"},
	{"Coréen", "kr", "kor ko"},
	{"Arabe", "sa", "ara ar"},
	{"Polonais", "pl", "pol pl"},
	{"Suédois", "se", "swe sv"},
	{"Norvégien", "no", "nor no nob nb nno nn"},
	{"Danois", "dk", "dan da"},
	{"Finnois", "fi", "fin fi"},
	{"Islandais", "is", "ice isl is"},
	{"Turc", "tr", "tur tr"},
	{"Hindi", "in", "hin hi"},
	{"Tamoul", "in", "tam ta"},
	{"Télougou", "in", "tel te"},
	{"Malayalam", "in", "mal ml"},
	{"Kannada", "in", "kan kn"},
	{"Marathi", "in", "mar mr"},
	{"Gujarati", "in", "guj gu"},
	{"Pendjabi", "in", "pan pa"},
	{"Bengali", "bd", "ben bn"},
	{"Ourdou", "pk", "urd ur"},
	{"Népalais", "np", "nep ne"},
	{"Cingalais", "lk", "sin si"},
	{"Thaï", "th", "tha th"},
	{"Vietnamien", "vn", "vie vi"},
	{"Indonésien", "id", "ind id"},
	{"Malais", "my", "may msa ms"},
	{"Philippin", "ph", "fil phi tgl tl"},
	{"Khmer", "kh", "khm km"},
	{"Lao", "la", "lao lo"},
	{"Birman", "mm", "bur mya my"},
	{"Mongol", "mn", "mon mn"},
	{"Grec", "gr", "gre ell el"},
	{"Hébreu", "il", "heb he"},
	{"Persan", "ir", "per fas fa"},
	{"Tchèque", "cz", "cze ces cs"},
	{"Slovaque", "sk", "slo slk sk"},
	{"Slovène", "si", "slv sl"},
	{"Hongrois", "hu", "hun hu"},
	{"Roumain", "ro", "rum ron ro"},
	{"Bulgare", "bg", "bul bg"},
	{"Ukrainien", "ua", "ukr uk"},
	{"Biélorusse", "by", "bel be"},
	{"Croate", "hr", "hrv hr"},
	{"Serbe", "rs", "srp sr"},
	{"Bosniaque", "ba", "bos bs"},
	{"Macédonien", "mk", "mac mkd mk"},
	{"Albanais", "al", "alb sqi sq"},
	{"Lituanien", "lt", "lit lt"},
	{"Letton", "lv", "lav lv"},
	{"Estonien", "ee", "est et"},
	{"Géorgien", "ge", "geo kat ka"},
	{"Arménien", "am", "arm hye hy"},
	{"Azerbaïdjanais", "az", "aze az"},
	{"Kazakh", "kz", "kaz kk"},
	{"Ouzbek", "uz", "uzb uz"},
	{"Irlandais", "ie", "gle ga"},
	{"Luxembourgeois", "lu", "ltz lb"},
	{"Maltais", "mt", "mlt mt"},
	{"Romanche", "ch", "roh rm"},
	{"Swahili", "tz", "swa sw"},
	{"Afrikaans", "za", "afr af"},
	{"Zoulou", "za", "zul zu"},
	{"Amharique", "et", "amh am"},
	{"Catalan", "es-ct", "cat ca"},
	{"Basque", "es-pv", "baq eus eu"},
	{"Galicien", "es-ga", "glg gl"},
}

var pays, noms = map[string]string{}, map[string]string{}

func init() {
	for _, l := range table {
		pays[l.nom] = l.pays
		for _, c := range strings.Fields(l.codes) {
			noms[c] = l.nom
		}
	}
}

// Nom donne le nom français d'un code de piste (« fre », « fr », « pt-BR »). Vide si le code est inconnu.
func Nom(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	if n := noms[code]; n != "" {
		return n
	}
	base, _, _ := strings.Cut(code, "-")
	return noms[base]
}

// Pays donne le symbole de drapeaux.svg pour un nom de langue (vide : pas de drapeau, la langue est écrite).
func Pays(nom string) string { return pays[nom] }

// Emoji donne le drapeau d'une langue en caractère, pour Discord. Vide pour une langue de région ou inconnue.
func Emoji(nom string) string {
	p := pays[nom]
	if len(p) != 2 {
		return ""
	}
	return string([]rune{'🇦' + rune(p[0]-'a'), '🇦' + rune(p[1]-'a')})
}

// Identifiants de langue : les mêmes chez Sonarr et Radarr jusqu'à 25, différents ensuite.
var communs = map[int]string{-2: "Originale", 1: "Anglais", 2: "Français", 3: "Espagnol", 4: "Allemand", 5: "Italien", 6: "Danois", 7: "Néerlandais",
	8: "Japonais", 9: "Islandais", 10: "Chinois", 11: "Russe", 12: "Polonais", 13: "Vietnamien", 14: "Suédois", 15: "Norvégien", 16: "Finnois",
	17: "Turc", 18: "Portugais", 19: "Flamand", 20: "Grec", 21: "Coréen", 22: "Hongrois", 23: "Hébreu", 24: "Lituanien", 25: "Tchèque"}
var series = map[int]string{26: "Arabe", 27: "Hindi", 28: "Bulgare", 29: "Malayalam", 30: "Ukrainien", 31: "Slovaque", 32: "Thaï", 33: "Portugais (Brésil)",
	34: "Espagnol (Amérique latine)", 35: "Roumain", 36: "Letton", 38: "Catalan", 47: "Azerbaïdjanais", 48: "Ouzbek", 50: "Ourdou", 51: "Romanche", 52: "Géorgien", 53: "Irlandais"}
var films = map[int]string{26: "Hindi", 27: "Roumain", 28: "Thaï", 29: "Bulgare", 30: "Portugais (Brésil)", 31: "Arabe", 32: "Ukrainien", 33: "Persan", 34: "Bengali",
	35: "Slovaque", 36: "Letton", 37: "Espagnol (Amérique latine)", 38: "Catalan", 43: "Tamoul", 45: "Télougou", 48: "Malayalam", 49: "Kannada", 50: "Albanais",
	51: "Afrikaans", 52: "Marathi", 53: "Philippin", 54: "Ourdou", 55: "Romanche", 56: "Mongol", 57: "Géorgien"}

// ParID nomme un identifiant de langue ; kind vaut « movie » ou « series ». Vide s'il est inconnu.
func ParID(kind string, id int) string {
	if n := communs[id]; n != "" {
		return n
	}
	if kind == "movie" {
		return films[id]
	}
	return series[id]
}
