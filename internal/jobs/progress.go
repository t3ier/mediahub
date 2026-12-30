package jobs

import (
	"fmt"
	"time"
)

// Avancement d'une tâche en cours d'exécution, lu par l'écran des tâches : « faites/total/heure » (total 0 : inconnu),
// vide quand la tâche ne tourne pas.
func (r *Runner) progress(key string, done, total int) {
	_ = r.Store.SetSetting(key+".progress", fmt.Sprintf("%d/%d/%d", done, total, time.Now().Unix()))
}

// WaitingKey : la tâche key a été lancée à la main et attend son tour (« 1 »), vide dès qu'elle commence.
func WaitingKey(key string) string { return key + ".waiting" }

// busy marque la tâche en cours jusqu'à l'appel de la fonction rendue : defer r.busy("clé")().
func (r *Runner) busy(key string) func() {
	r.progress(key, 0, 0)
	return func() { _ = r.Store.SetSetting(key+".progress", "") }
}
