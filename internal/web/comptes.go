package web

import (
	"net/http"
	"strconv"
	"strings"

	"mediahub/internal/auth"
	"mediahub/internal/store"
)

// memberRoutes : tout ce qu'un compte non administrateur peut appeler. Tout le reste est refusé, y compris les
// routes ajoutées plus tard : parcourir et consulter, ajouter un film ou une série, lancer la recherche automatique.
var memberRoutes = map[string]bool{
	"GET /{$}": true, "GET /": true, "GET /bibliotheque": true, "GET /media/{id}": true, "GET /media/{id}/saison/{n}": true,
	"GET /activite": true, "GET /activite/metriques": true, "GET /calendrier": true, "GET /ajouter": true,
	"GET /img": true, "GET /recherche/suggestions": true, "GET /reglages": true,
	"POST /ajouter": true, "POST /media/{id}/recherche/auto": true, "POST /logout": true,
}

// readOnly marque la réponse d'un compte non administrateur : la page est rendue sans les commandes réservées.
type readOnly struct{ http.ResponseWriter }

func (s *Server) accounts(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	list, err := s.Store.Accounts()
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, "comptes", http.StatusOK, view{Title: "Comptes", User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: list})
}

func (s *Server) accountSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	const back = "/reglages/comptes"
	id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
	role := r.PostFormValue("role")
	if role != store.RoleAdmin {
		role = store.RoleMember
	}
	pw := r.PostFormValue("password")
	var err error
	msg := "Enregistré"
	switch r.PostFormValue("action") {
	case "ajouter":
		name := strings.TrimSpace(r.PostFormValue("user"))
		if name == "" || len(name) > 64 {
			redirectMsg(w, r, back, "Nom d'utilisateur vide ou trop long")
			return
		}
		var hash string
		if hash, err = auth.HashPassword(pw); err == nil {
			err = s.Store.AddAccount(name, hash, role)
		}
		msg = "Compte créé"
	case "modifier":
		// le mot de passe d'abord : s'il est refusé, rien n'est changé
		var hash string
		if pw != "" {
			if hash, err = auth.HashPassword(pw); err != nil {
				break
			}
		}
		if err = s.Store.SetRole(id, role); err == nil && hash != "" {
			err = s.Store.SetPassword(id, hash, sess.ID)
		}
	case "supprimer":
		if id == sess.UserID {
			redirectMsg(w, r, back, "Impossible de supprimer votre propre compte")
			return
		}
		err = s.Store.DeleteAccount(id)
		msg = "Compte supprimé"
	default:
		redirectMsg(w, r, back, "Action inconnue")
		return
	}
	if err != nil {
		msg = "Non enregistré : " + err.Error()
	}
	redirectMsg(w, r, back, msg)
}
