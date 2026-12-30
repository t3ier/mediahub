package decision

import (
	"fmt"
	"strings"
)

// Spécifications de décision portées de Sonarr 4.0.20.3014 et Radarr 6.4.4.10685.
// Seules celles qui interviennent dans les décisions de l'instance sont portées, par ordre de fréquence
// (voir l'annexe M3 du plan). Chacune renvoie nil quand la release est acceptée.

// Rejection est un motif de rejet : Code stable (comparaisons, filtres), Message lisible.
type Rejection struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func reject(code, format string, a ...any) *Rejection {
	return &Rejection{Code: code, Message: fmt.Sprintf(format, a...)}
}

// Codes de rejet (reprennent les DownloadRejectionReason des applications).
const (
	RejQualityNotWanted      = "QualityNotWanted"
	RejMinimumScore          = "CustomFormatMinimumScore"
	RejAboveMaximumSize      = "AboveMaximumSize"
	RejDiskCutoffMet         = "DiskCutoffMet"
	RejDiskHigherPreference  = "DiskHigherPreference"
	RejDiskHigherRevision    = "DiskHigherRevision"
	RejDiskScoreCutoff       = "DiskCustomFormatCutoffMet"
	RejDiskScore             = "DiskCustomFormatScore"
	RejDiskScoreIncrement    = "DiskCustomFormatScoreIncrement"
	RejDiskScoreDrop         = "DiskCustomFormatScoreDrop"
	RejDiskUpgradesNotAllowd = "DiskUpgradesNotAllowed"
)

// QualityAllowed : la qualité (ou son groupe) est autorisée dans le profil (QualityAllowedByProfileSpecification).
func (p *Profile) QualityAllowed(qualityID int) bool {
	return p.items[p.Index(qualityID)].Allowed
}

// CheckQualityAllowed renvoie un rejet si la qualité n'est pas voulue par le profil.
func (p *Profile) CheckQualityAllowed(qualityID int, qualityName string) *Rejection {
	if !p.QualityAllowed(qualityID) {
		return reject(RejQualityNotWanted, "%s is not wanted in profile", qualityName)
	}
	return nil
}

// CheckMinimumScore : CustomFormatAllowedByProfileSpecification. what vaut « Series » ou « Movie's ».
func (p *Profile) CheckMinimumScore(score int, formatNames []string, what string) *Rejection {
	if score < p.MinFormatScore {
		return reject(RejMinimumScore, "Custom Formats %s have score %d below %s profile minimum %d",
			strings.Join(formatNames, ", "), score, what, p.MinFormatScore)
	}
	return nil
}

// MaxPerMinute : seule limite de taille, la même pour toutes les qualités (décision du 30/12/2026) : 2 Go par minute.
// Aucun minimum. Écart voulu avec Sonarr et Radarr, dont les tailles par qualité bloquaient de bonnes releases.
const MaxPerMinute = 2 << 30

func humanSize(b float64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for b >= 1024 && i < len(units)-1 {
		b /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %s", b, units[i])
}

func checkSize(size int64, runtime int, label string) *Rejection {
	if max := int64(runtime) * MaxPerMinute; size > max {
		return reject(RejAboveMaximumSize, "%s is larger than maximum allowed %s (for %s)", humanSize(float64(size)), humanSize(float64(max)), label)
	}
	return nil
}

// SonarrSize contrôle la taille d'une release de série. runtimes = durée de chaque épisode concerné (0 = inconnue, repli
// sur seriesRuntime, sinon 45 min). Les spéciaux sont acceptés.
func SonarrSize(size int64, special bool, seriesRuntime int, runtimes []int) *Rejection {
	if special || len(runtimes) == 0 {
		return nil
	}
	if seriesRuntime <= 0 {
		seriesRuntime = 45
	}
	total := 0
	for _, r := range runtimes {
		if r > 0 {
			total += r
		} else {
			total += seriesRuntime
		}
	}
	label := fmt.Sprintf("%dmin", total)
	if len(runtimes) != 1 {
		label = fmt.Sprintf("%dx %dmin", len(runtimes), total)
	}
	return checkSize(size, total, label)
}

// RadarrSize contrôle la taille d'une release de film (110 min quand la durée est inconnue).
func RadarrSize(size int64, movieRuntime int, movieTitle string) *Rejection {
	if movieRuntime <= 0 {
		movieRuntime = 110
	}
	return checkSize(size, movieRuntime, movieTitle)
}

// DiskFile est un fichier existant que la release remplacerait.
type DiskFile struct {
	Quality QualityModel
	Score   int // score du profil, bonus de l'indexeur compris
}

// CheckDiskUpgrade : UpgradeDiskSpecification (identique chez Sonarr et Radarr, hors texte du cutoff).
// qualityName/ itemName servent seulement aux messages.
func (p *Profile) CheckDiskUpgrade(s Settings, files []DiskFile, next QualityModel, nextScore int, itemName func(id int) string) *Rejection {
	for _, f := range files {
		if !p.CutoffNotMet(f.Quality, f.Score, &next) {
			cutoff := p.Cutoff
			if !p.UpgradeAllowed {
				cutoff = p.firstAllowedQualityID()
			}
			return reject(RejDiskCutoffMet, "Existing file meets cutoff: %s", itemName(cutoff))
		}
		switch p.IsUpgradable(s, f.Quality, f.Score, next, nextScore) {
		case RejectNone:
			continue
		case RejectBetterQuality:
			return reject(RejDiskHigherPreference, "Existing file on disk is of equal or higher preference: %s", itemName(f.Quality.ID))
		case RejectBetterRevision:
			return reject(RejDiskHigherRevision, "Existing file on disk is of equal or higher revision: %d", f.Quality.Revision.Version)
		case RejectQualityCutoff:
			return reject(RejDiskCutoffMet, "Existing file on disk meets quality cutoff: %s", itemName(p.Cutoff))
		case RejectCustomFormatCutoff:
			return reject(RejDiskScoreCutoff, "Existing file on disk meets Custom Format cutoff: %d", p.CutoffFormatScore)
		case RejectCustomFormatScore:
			return reject(RejDiskScore, "Existing file on disk has a equal or higher Custom Format score: %d", f.Score)
		case RejectMinCustomFormatScore:
			return reject(RejDiskScoreIncrement, "Existing file on disk has Custom Format score within Custom Format score increment: %d", p.MinUpgradeFormatScore)
		case RejectScoreDrop:
			return reject(RejDiskScoreDrop, "Upgrade would lower the Custom Format score of the existing file: %d (minimum difference %d)", f.Score, p.MinUpgradeFormatScore)
		case RejectUpgradesNotAllowed:
			return reject(RejDiskUpgradesNotAllowd, "Existing file on disk and Quality Profile '%s' does not allow upgrades", p.Name)
		}
	}
	return nil
}
