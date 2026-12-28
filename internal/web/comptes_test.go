package web

import (
	"os"
	"regexp"
	"testing"

	"mediahub/internal/store"
)

// Toute route d'écriture est refusée à un membre, sauf l'ajout, la recherche automatique et la déconnexion.
func TestRoutesMembre(t *testing.T) {
	src, err := os.ReadFile("web.go")
	if err != nil {
		t.Fatal(err)
	}
	declared := map[string]bool{}
	for _, m := range regexp.MustCompile(`mux\.HandleFunc\("((?:GET|POST) [^"]*)"`).FindAllStringSubmatch(string(src), -1) {
		declared[m[1]] = true
	}
	var posts int
	for route := range memberRoutes {
		if !declared[route] {
			t.Errorf("route permise inconnue : %s", route)
		}
		if route[0] == 'P' {
			posts++
		}
	}
	if posts != 3 {
		t.Errorf("un membre a %d routes d'écriture, attendu 3", posts)
	}
}

// Le dernier administrateur ne peut être ni rétrogradé ni supprimé.
func TestDernierAdmin(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.DB.Close()
	if err := st.UpsertUser("a", "x"); err != nil {
		t.Fatal(err)
	}
	if err := st.AddAccount("m", "x", store.RoleMember); err != nil {
		t.Fatal(err)
	}
	list, err := st.Accounts()
	if err != nil || len(list) != 2 || list[0].Role != store.RoleAdmin {
		t.Fatalf("%v %v", list, err)
	}
	if err := st.SetRole(list[0].ID, store.RoleMember); err != store.ErrLastAdmin {
		t.Errorf("rétrogradation : %v", err)
	}
	if err := st.DeleteAccount(list[0].ID); err != store.ErrLastAdmin {
		t.Errorf("suppression : %v", err)
	}
	if err := st.DeleteAccount(list[1].ID); err != nil {
		t.Errorf("membre : %v", err)
	}
}
