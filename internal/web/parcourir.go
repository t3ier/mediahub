package web

import (
	"fmt"
	"html/template"
	"net/http"
	"os"
	"os/user"
	"path"
	"regexp"
	"sort"
	"strings"

	"mediahub/internal/store"
)

// Sélecteur de dossier du serveur (fenêtre « Parcourir » des dossiers racines) : fragment HTML qui liste les sous-dossiers
// d'un chemin. Lecture seule, réservé aux utilisateurs connectés ; rien n'est jamais créé ni modifié ici.

const parcoursMax = 500

var lecteurWindows = regexp.MustCompile(`^[A-Za-z]:/?$`)

// systemes : pseudo-systèmes de fichiers du noyau, sans intérêt pour ranger une bibliothèque.
var systemes = map[string]bool{"proc": true, "sys": true, "dev": true, "run": true}

// disquesMontes : points de montage de vrais disques (Linux), pour les proposer d'un clic. Vide ailleurs.
func disquesMontes() []string {
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return nil
	}
	reels := map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "ntfs": true, "ntfs3": true,
		"fuseblk": true, "exfat": true, "vfat": true, "nfs": true, "nfs4": true, "cifs": true, "f2fs": true}
	seen := map[string]bool{}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || !reels[f[2]] {
			continue
		}
		mp := strings.ReplaceAll(f[1], `\040`, " ")
		if mp == "/" || seen[mp] || strings.HasPrefix(mp, "/boot") || strings.HasPrefix(mp, "/snap") || strings.HasPrefix(mp, "/var/lib/docker") {
			continue
		}
		seen[mp] = true
		out = append(out, mp)
	}
	sort.Strings(out)
	return out
}

// parcoursDepart : le dossier d'où partir : le chemin demandé, sinon son plus proche parent existant, sinon /data, sinon /.
func parcoursDepart(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if strings.HasPrefix(p, "/") || lecteurWindows.MatchString(p) || (len(p) > 2 && p[1] == ':' && p[2] == '/') {
		p = path.Clean(p)
		for {
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				return p
			}
			up := path.Dir(p)
			if up == p {
				break
			}
			p = up
		}
	}
	if fi, err := os.Stat("/data"); err == nil && fi.IsDir() {
		return "/data"
	}
	return "/"
}

func estRacine(p string) bool { return p == "/" || lecteurWindows.MatchString(p) }

func (s *Server) lienDossier(p, nom, ic string) string {
	return fmt.Sprintf(`<button type="button" class="ligne-dossier" data-va="%s" title="%s">%s<span class="mono tronque">%s</span></button>`,
		template.HTMLEscapeString(p), template.HTMLEscapeString(p), s.icon(ic), template.HTMLEscapeString(nom))
}

func (s *Server) parcourir(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	cur := parcoursDepart(r.URL.Query().Get("chemin"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	des, err := os.ReadDir(cur)
	if err != nil {
		fmt.Fprintf(w, `<p class="flash" role="status">Dossier illisible : %s</p>`, template.HTMLEscapeString(cur))
		fmt.Fprintf(w, `<span hidden data-courant="%s"></span>`, template.HTMLEscapeString(cur))
		return
	}
	type d struct{ nom, chemin string }
	var dirs []d
	for _, de := range des {
		n := de.Name()
		if strings.HasPrefix(n, ".") || (cur == "/" && systemes[n]) {
			continue
		}
		full := path.Join(cur, n)
		if !de.IsDir() {
			if de.Type()&os.ModeSymlink == 0 {
				continue
			}
			if fi, err := os.Stat(full); err != nil || !fi.IsDir() {
				continue
			}
		}
		dirs = append(dirs, d{n, full})
	}
	sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i].nom) < strings.ToLower(dirs[j].nom) })

	why := refusEcriture(cur)
	ecrit := "1"
	if why != refusAucun {
		ecrit = "0"
	}
	fmt.Fprintf(w, `<p class="mono tronque" title="%s" data-courant="%s" data-ecrit="%s">%s</p>`, template.HTMLEscapeString(cur), template.HTMLEscapeString(cur), ecrit, template.HTMLEscapeString(cur))
	if why != refusAucun {
		fmt.Fprintf(w, `<p class="aide">%s mediahub ne peut pas écrire ici.</p>`, s.icon("alerte"))
	}
	fmt.Fprint(w, `<div class="parcours">`)
	if !estRacine(cur) {
		fmt.Fprint(w, s.lienDossier(path.Dir(cur), "Dossier parent", "monter"))
	}
	if estRacine(cur) {
		for _, m := range disquesMontes() {
			fmt.Fprint(w, s.lienDossier(m, m+" (disque monté)", "disque"))
		}
	}
	for i, x := range dirs {
		if i >= parcoursMax {
			break
		}
		fmt.Fprint(w, s.lienDossier(x.chemin, x.nom, "dossier"))
	}
	if len(dirs) == 0 {
		fmt.Fprint(w, `<p class="muted">Aucun sous-dossier.</p>`)
	}
	if len(dirs) > parcoursMax {
		fmt.Fprintf(w, `<p class="aide">%d dossiers affichés sur %d : saisis le chemin à la main pour aller plus loin.</p>`, parcoursMax, len(dirs))
	}
	fmt.Fprint(w, `</div>`)
}

type refus int

const (
	refusAucun refus = iota
	refusLectureSeule
	refusDroits
)

// shQuote : un chemin entre apostrophes, sûr à coller dans un terminal.
func shQuote(p string) string { return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'" }

// aideEcriture : les étapes à suivre sur le serveur (en SSH) pour que mediahub puisse écrire dans le dossier.
func (s *Server) aideEcriture(w http.ResponseWriter, cur string, why refus) {
	svc := "mediahub"
	if u, err := user.Current(); err == nil && u.Username != "" {
		svc = u.Username
	}
	n := 0
	cmd := func(c string) string {
		n++
		return fmt.Sprintf(`<div class="copie"><code id="cmd-%d">%s</code><button type="button" class="btn-secondaire btn-s" data-copie="cmd-%d">%s Copier</button></div>`,
			n, template.HTMLEscapeString(c), n, s.icon("copier"))
	}
	q, e := shQuote(cur), template.HTMLEscapeString
	fmt.Fprint(w, `<div class="aide-ecriture" role="note">`)
	if why == refusDroits {
		fmt.Fprintf(w, `<h3>%s Droits d'écriture manquants</h3><p class="aide">Le service tourne sous l'utilisateur <code>%s</code>, qui n'a pas le droit d'écrire ici. Connecte-toi en SSH au serveur puis :</p><ol class="etapes-ssh">`, s.icon("alerte"), e(svc))
		fmt.Fprintf(w, `<li><p>Regarde le propriétaire et les droits du dossier.</p>%s</li>`, cmd("ls -ld "+q))
		fmt.Fprintf(w, `<li><p>Donne le dossier à <code>%s</code>.</p>%s</li>`, e(svc), cmd("sudo chown "+svc+":"+svc+" "+q))
		fmt.Fprintf(w, `<li><p>Si le dossier doit rester à un autre propriétaire, ouvre au moins les droits au groupe.</p>%s</li>`, cmd("sudo chmod g+rwx "+q))
		fmt.Fprintf(w, `<li><p>Ferme cette fenêtre, rouvre « Parcourir » : l'avertissement doit avoir disparu.</p></li></ol>`)
	} else {
		fmt.Fprintf(w, `<h3>%s Dossier en lecture seule pour mediahub</h3><p class="aide">Soit le disque est monté en lecture seule, soit le service n'a pas le droit d'écrire à cet endroit. Connecte-toi en SSH au serveur puis :</p><ol class="etapes-ssh">`, s.icon("alerte"))
		fmt.Fprintf(w, `<li><p>Regarde comment le disque est monté. Si <code>ro</code> apparaît dans la colonne OPTIONS, passe à l'étape 2 ; sinon à l'étape 3.</p>%s</li>`, cmd("findmnt -T "+q+" -o TARGET,SOURCE,FSTYPE,OPTIONS"))
		fmt.Fprintf(w, `<li><p>Disque en lecture seule : remonte-le en écriture.</p>%s<p class="aide">Si <code>ro</code> revient, le système l'a verrouillé après une erreur : lis <code>dmesg | tail -30</code>, démonte le disque, lance <code>sudo fsck -f /dev/sdXN</code> (le bon périphérique est dans la colonne SOURCE), puis remonte-le. Vérifie aussi que sa ligne de <code>/etc/fstab</code> n'a pas l'option <code>ro</code>.</p></li>`,
			cmd(`sudo mount -o remount,rw "$(findmnt -T `+q+` -no TARGET)"`))
		fmt.Fprintf(w, `<li><p>Disque en écriture (pas de <code>ro</code>) : le bac à sable du service bloque ce dossier. Ajoute-le aux dossiers autorisés de l'unité systemd. Un éditeur s'ouvre : écris les deux lignes ci-dessous, enregistre, quitte.</p>%s<div class="copie"><code id="cmd-%d">[Service]
ReadWritePaths=-%s</code><button type="button" class="btn-secondaire btn-s" data-copie="cmd-%d">%s Copier</button></div></li>`,
			cmd("sudo systemctl edit mediahub"), n+1, e(strings.ReplaceAll(cur, " ", `\x20`)), n+1, s.icon("copier"))
		n++
		fmt.Fprintf(w, `<li><p>Applique le changement.</p>%s</li>`, cmd("sudo systemctl restart mediahub"))
		fmt.Fprintf(w, `<li><p>Vérifie que <code>%s</code> est propriétaire du dossier (sinon : <code>sudo chown %s:%s %s</code>), puis rouvre « Parcourir » : l'avertissement doit avoir disparu.</p></li></ol>`, e(svc), e(svc), e(svc), e(shQuote(cur)))
	}
	fmt.Fprint(w, `</div>`)
}

// aideEcritureFragment : le détail des étapes, affiché dans la popup « Que faire ? » de la page des dossiers.
func (s *Server) aideEcritureFragment(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	cur := parcoursDepart(r.URL.Query().Get("chemin"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	why := refusEcriture(cur)
	if why == refusAucun {
		fmt.Fprintf(w, `<p class="muted">mediahub peut écrire dans %s : rien à faire.</p>`, template.HTMLEscapeString(cur))
		return
	}
	s.aideEcriture(w, cur, why)
}
