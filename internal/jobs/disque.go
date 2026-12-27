package jobs

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	"mediahub/internal/importer"
	"mediahub/internal/notify"
	"mediahub/internal/store"
)

// DiskReserveKey : part du disque de la bibliothèque à garder libre, en pourcentage de sa taille.
const DiskReserveKey = "disk.reserve_pct"

// DiskReservePct : la part réglée, 10 % par défaut.
func DiskReservePct(st *store.Store) float64 {
	if v, ok, _ := st.Setting(DiskReserveKey); ok {
		if p, err := strconv.ParseFloat(v, 64); err == nil && p >= 0 && p < 100 {
			return p
		}
	}
	return 10
}

// diskShort dit pourquoi on ne télécharge plus : ce qui est déjà lancé, plus extra octets, entamerait la réserve.
// "" si la place suffit, ou si le volume ne se mesure pas.
func diskShort(db *sql.DB, pct float64, free, total uint64, extra int64) string {
	if total == 0 || pct <= 0 {
		return ""
	}
	var pending int64
	_ = db.QueryRow(`SELECT COALESCE(SUM(size),0) FROM download WHERE state IN ('grabbed','downloading')`).Scan(&pending)
	if float64(free)-float64(pending)-float64(extra) >= float64(total)*pct/100 {
		return ""
	}
	return fmt.Sprintf("espace disque : il ne resterait pas les %g %% à garder libres (%.0f Go libres, %.0f Go en cours de téléchargement)", pct, float64(free)/1e9, float64(pending)/1e9)
}

// DiskShort : diskShort sur le volume de la bibliothèque.
func (r *Runner) DiskShort(extra int64) string {
	free, total, ok := importer.Space(r.Cfg.Automation.LibraryRoot)
	if !ok {
		return ""
	}
	why := diskShort(r.Store.DB, DiskReservePct(r.Store), free, total, extra)
	if why != "" {
		r.alertDisk(why)
	}
	return why
}

// diskAlertKey : date de la dernière notification « espace disque manquant » (une par jour au plus).
const diskAlertKey = "disk.alerted_at"

func (r *Runner) alertDisk(why string) {
	now := r.now()
	if v, ok, _ := r.Store.Setting(diskAlertKey); ok {
		if t, err := time.Parse(time.RFC3339, v); err == nil && now.Sub(t) < 24*time.Hour {
			return
		}
	}
	_ = r.Store.SetSetting(diskAlertKey, now.UTC().Format(time.RFC3339))
	r.emit(context.Background(), notify.Message{Event: "disk_full", Title: "Espace disque manquant",
		Fields: []notify.Field{{Key: "reason", Name: "Raison", Value: why}}})
}
