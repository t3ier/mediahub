package jobs

import "testing"

func TestUpgradeTasks(t *testing.T) {
	for key, want := range map[string]string{"upgrades-recent": "toutes les 3 heures", "upgrades-old": "tous les 7 jours"} {
		task, ok := taskByKey(key)
		if !ok {
			t.Fatal("tâche absente", key)
		}
		if got := Every(task, TaskState{Enabled: true, Value: taskDefault(nil, key)}); got != want {
			t.Errorf("%s : %q, attendu %q", key, got, want)
		}
	}
}
