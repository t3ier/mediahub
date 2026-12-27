package decision

import (
	"encoding/json"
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
	RejBelowMinimumSize      = "BelowMinimumSize"
	RejAboveMaximumSize      = "AboveMaximumSize"
	RejUnknownRuntime        = "UnknownRuntime"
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

// QualitySize : taille minimale / maximale d'une qualité, en Mo par minute (nil = non définie ; max 0 = illimitée).
type QualitySize struct {
	Min *float64
	Max *float64
}

// ParseQualitySizes lit /api/v3/qualitydefinition : identifiant de qualité → tailles.
func ParseQualitySizes(raw []byte) (map[int]QualitySize, error) {
	var in []struct {
		Quality struct {
			ID int `json:"id"`
		} `json:"quality"`
		MinSize *float64 `json:"minSize"`
		MaxSize *float64 `json:"maxSize"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	out := map[int]QualitySize{}
	for _, d := range in {
		out[d.Quality.ID] = QualitySize{Min: d.MinSize, Max: d.MaxSize}
	}
	return out, nil
}

const megabyte = 1024 * 1024

func humanSize(b float64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for b >= 1024 && i < len(units)-1 {
		b /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %s", b, units[i])
}

func checkSize(size int64, runtime int, q QualitySize, label string) *Rejection {
	if q.Min != nil {
		min := *q.Min * megabyte * float64(runtime)
		if float64(size) < min {
			return reject(RejBelowMinimumSize, "%s is smaller than minimum allowed %s (for %s)", humanSize(float64(size)), humanSize(min), label)
		}
	}
	if q.Max != nil && *q.Max != 0 {
		max := *q.Max * megabyte * float64(runtime)
		if float64(size) > max {
			return reject(RejAboveMaximumSize, "%s is larger than maximum allowed %s (for %s)", humanSize(float64(size)), humanSize(max), label)
		}
	}
	return nil
}

// SonarrSize : AcceptableSizeSpecification de Sonarr. runtimes = durée de chaque épisode concerné
// (0 = inconnue, repli sur seriesRuntime). Les spéciaux et tailles inconnues sont acceptés.
// defaultRuntime45 : la série n'a pas de durée mais tous les épisodes sortent dans les 24 h du premier de la saison
// (décision à prendre par l'appelant, qui connaît le calendrier).
func SonarrSize(size int64, special bool, seriesRuntime int, runtimes []int, q QualitySize) *Rejection {
	if special || size == 0 {
		return nil
	}
	total := 0
	for _, r := range runtimes {
		if r > 0 {
			total += r
		} else {
			total += seriesRuntime
		}
	}
	if total == 0 {
		return reject(RejUnknownRuntime, "Runtime of all episodes is 0, unable to validate size until it is available")
	}
	label := fmt.Sprintf("%dmin", total)
	if len(runtimes) != 1 {
		label = fmt.Sprintf("%dx %dmin", len(runtimes), total)
	}
	return checkSize(size, total, q, label)
}

// RadarrSize : AcceptableSizeSpecification de Radarr (durée par défaut 110 min ; le minimum s'applique toujours).
func RadarrSize(size int64, movieRuntime int, movieTitle string, q QualitySize) *Rejection {
	if size == 0 {
		return nil
	}
	if movieRuntime == 0 {
		movieRuntime = 110
	}
	return checkSize(size, movieRuntime, q, movieTitle)
}

// DiskFile est un fichier existant que la release remplacerait.
type DiskFile struct {
	Quality QualityModel
	Formats []int
}

// CheckDiskUpgrade : UpgradeDiskSpecification (identique chez Sonarr et Radarr, hors texte du cutoff).
// qualityName/ itemName servent seulement aux messages.
func (p *Profile) CheckDiskUpgrade(s Settings, files []DiskFile, next QualityModel, nextFormats []int, itemName func(id int) string) *Rejection {
	for _, f := range files {
		if !p.CutoffNotMet(f.Quality, f.Formats, &next) {
			cutoff := p.Cutoff
			if !p.UpgradeAllowed {
				cutoff = p.firstAllowedQualityID()
			}
			return reject(RejDiskCutoffMet, "Existing file meets cutoff: %s", itemName(cutoff))
		}
		switch p.IsUpgradable(s, f.Quality, f.Formats, next, nextFormats) {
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
			return reject(RejDiskScore, "Existing file on disk has a equal or higher Custom Format score: %d", p.Score(f.Formats))
		case RejectMinCustomFormatScore:
			return reject(RejDiskScoreIncrement, "Existing file on disk has Custom Format score within Custom Format score increment: %d", p.MinUpgradeFormatScore)
		case RejectScoreDrop:
			return reject(RejDiskScoreDrop, "Upgrade would lower the Custom Format score of the existing file: %d (minimum difference %d)", p.Score(f.Formats), p.MinUpgradeFormatScore)
		case RejectUpgradesNotAllowed:
			return reject(RejDiskUpgradesNotAllowd, "Existing file on disk and Quality Profile '%s' does not allow upgrades", p.Name)
		}
	}
	return nil
}
