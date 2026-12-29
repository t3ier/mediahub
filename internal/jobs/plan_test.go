package jobs

import (
	"context"
	"os"
	"testing"
	"time"

	"mediahub/internal/fr"
)

// h : décembre 2026, heure de Paris (le 28 est un lundi).
func h(day, hour, min int) time.Time {
	return time.Date(2026, 12, day, hour, min, 0, 0, fr.Local(time.Now()).Location())
}

func TestPlanHeuresPrecises(t *testing.T) {
	s := TaskState{Enabled: true, Days: []int{1, 4}, Times: []int{at(6, 15), at(19, 0)}} // lundi et jeudi
	for _, c := range []struct {
		name      string
		last, now time.Time
		due       bool
		next      time.Time
	}{
		{"avant l'heure", h(24, 19, 0), h(28, 6, 14), false, h(28, 6, 15)},
		{"à l'heure", h(24, 19, 0), h(28, 6, 15), true, h(28, 19, 0)},
		{"déjà passée", h(28, 6, 15), h(28, 12, 0), false, h(28, 19, 0)},
		{"jour non coché", h(28, 19, 0), h(29, 19, 0), false, h(31, 6, 15)},
		{"manquée, serveur arrêté", h(24, 19, 0), h(30, 10, 0), true, h(31, 6, 15)},
	} {
		if got := s.Due(c.last, c.now); got != c.due {
			t.Errorf("%s : due %v", c.name, got)
		}
		if got := s.Next(c.last, c.now); !got.Equal(c.next) {
			t.Errorf("%s : prochain %v, attendu %v", c.name, got, c.next)
		}
	}
	s.Since = h(28, 7, 0)
	if s.Due(h(24, 19, 0), h(28, 12, 0)) {
		t.Error("enregistrer après l'heure ne doit rien lancer")
	}
	if s.Enabled = false; s.Due(h(1, 0, 0), h(28, 20, 0)) || !s.Next(h(1, 0, 0), h(28, 20, 0)).IsZero() {
		t.Error("une tâche désactivée ne passe jamais")
	}
}

func TestPlanFrequence(t *testing.T) {
	s := TaskState{Enabled: true, Every: 60, Days: []int{1}, From: at(22, 0), To: at(2, 0)} // nuit du lundi au mardi
	for _, c := range []struct {
		now time.Time
		due bool
	}{{h(28, 21, 59), false}, {h(28, 22, 0), true}, {h(29, 1, 30), true}, {h(29, 2, 1), false}, {h(29, 22, 0), false}, {h(28, 1, 0), false}} {
		if got := s.Due(h(20, 0, 0), c.now); got != c.due {
			t.Errorf("%v : %v", c.now, got)
		}
	}
	if s.Due(h(28, 22, 30), h(28, 23, 0)) {
		t.Error("moins d'une heure après le dernier passage")
	}
	if n := s.Next(h(29, 1, 30), h(29, 1, 40)); !n.Equal(h(35, 22, 0)) {
		t.Errorf("prochain : %v", n)
	}
}

func TestPlanEnClair(t *testing.T) {
	for want, s := range map[string]TaskState{
		"chaque jour à 07:00 et 19:00":                         taskDefault(nil, "missing"),
		"le lundi à 00:30":                                     taskDefault(nil, "upgrades-old"),
		"toutes les 30 minutes":                                taskDefault(nil, "feeds"),
		"toutes les heures, de 08:00 à 23:00":                  taskDefault(nil, "update"),
		"du lundi au vendredi à 06:00":                         {Enabled: true, Days: []int{1, 2, 3, 4, 5}, Times: []int{360}},
		"toutes les 2 heures, le lundi, le jeudi et le samedi": {Enabled: true, Every: 120, Days: []int{1, 4, 6}},
		"désactivée":                                           {},
	} {
		if got := Every(s); got != want {
			t.Errorf("%q, attendu %q", got, want)
		}
	}
	for _, task := range Tasks {
		if err := taskDefault(nil, task.Key).check(task.Key); err != nil {
			t.Errorf("%s : %v", task.Key, err)
		}
	}
}

func TestPlanEnregistre(t *testing.T) {
	r := newRunner(t, h(28, 12, 0), "")
	_ = r.Store.SetSetting("task.missing.off", "1") // ancien réglage : reste désactivée
	if LoadTask(r.Store, r.Cfg, "missing").Enabled {
		t.Error("la désactivation d'avant doit être gardée")
	}
	_ = r.Store.SetSetting("posters.last", "2026-12-28") // ancienne date : pas de second passage le même jour
	if due, _ := r.due("posters", h(28, 12, 0)); due {
		t.Error("affiches déjà faites aujourd'hui")
	}
	if due, _ := r.due("posters", h(29, 6, 45)); !due {
		t.Error("affiches à faire le lendemain")
	}
	for _, s := range []TaskState{{}, {Every: 2}, {Times: []int{1440}}, {Days: []int{8}, Times: []int{60}}} {
		if SaveTask(r.Store, "missing", s, h(28, 12, 0)) == nil {
			t.Errorf("accepté : %+v", s)
		}
	}
	if err := SaveTask(r.Store, "missing", TaskState{Enabled: true, Days: []int{3, 1, 3}, Times: []int{600, 60, 600}}, h(28, 12, 0)); err != nil {
		t.Fatal(err)
	}
	if s := LoadTask(r.Store, r.Cfg, "missing"); Every(s) != "le lundi et le mercredi à 01:00 et 10:00" {
		t.Errorf("relu : %s", Every(s))
	}
}

// Une recherche lancée à la main puis coupée par un redémarrage reprend, sans refaire ce qui l'était déjà.
func TestPlanReprise(t *testing.T) {
	r := newRunner(t, h(30, 12, 0), "") // mercredi : pas le jour de la tâche
	r.ran("upgrades-old", h(28, 0, 30))
	if due, _ := r.due("upgrades-old", h(30, 11, 0)); due {
		t.Fatal("pas avant lundi")
	}
	r.force = map[string]bool{"upgrades-old": true}
	_ = r.Store.SetSetting("upgrades-old.last_run", "")
	if due, forced := r.due("upgrades-old", h(30, 12, 0)); !due || !forced {
		t.Fatal("lancée à la main")
	}
	if due, forced := r.due("upgrades-old", h(30, 12, 20)); !due || forced {
		t.Fatal("interrompue : doit reprendre")
	}
	if d := r.already("upgrades-old", h(30, 12, 20), nil); d != 20*time.Minute+time.Second {
		t.Errorf("déjà cherché depuis %v, attendu le lancement à la main", d)
	}
	r.ran("upgrades-old", h(30, 13, 0))
	if due, _ := r.due("upgrades-old", h(30, 14, 0)); due {
		t.Fatal("terminée : pas de nouveau passage")
	}
}

func TestSauvegardeUneFoisParHeurePrevue(t *testing.T) {
	r := newRunner(t, h(28, 1, 44), "")
	r.ran("backup", h(27, 1, 45))
	for _, c := range []struct {
		now  time.Time
		want int
	}{{h(28, 1, 44), 0}, {h(28, 1, 45), 1}, {h(28, 1, 46), 1}, {h(29, 1, 45), 2}} {
		r.Now = func() time.Time { return c.now }
		r.follow(context.Background())
		if l, _ := os.ReadDir(r.Cfg.Backup.Dir); len(l) != c.want {
			t.Errorf("%v : %d sauvegardes, attendu %d", c.now, len(l), c.want)
		}
	}
}
