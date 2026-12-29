package decision

// Port de UpgradableSpecification de Sonarr 4.0.20.3014 (Radarr 6.4.4 suit la même structure).

// Revision d'une qualité (proper / repack / real).
type Revision struct {
	Version int
	Real    int
}

func (r Revision) compare(o Revision) int {
	switch {
	case r.Real > o.Real:
		return 1
	case r.Real < o.Real:
		return -1
	case r.Version > o.Version:
		return 1
	case r.Version < o.Version:
		return -1
	}
	return 0
}

// QualityModel est une qualité identifiée par son identifiant, avec sa révision.
type QualityModel struct {
	ID       int
	Revision Revision
}

// Settings regroupe les réglages globaux qui influencent la décision.
type Settings struct {
	// PreferPropers vaut false quand « downloadPropersAndRepacks » est « doNotPrefer » (cas de l'utilisateur).
	PreferPropers bool
	// NoScoreDrop : écart voulu avec Sonarr/Radarr. Une mise à niveau n'a pas le droit de baisser le score de formats
	// personnalisés, sauf si « différence minimale de score » du profil est négative (ex. −200 : baisse de 200 tolérée).
	// Faux = comportement fidèle à Sonarr/Radarr (utilisé par les tests de corpus).
	NoScoreDrop bool
}

// RejectReason explique pourquoi une release n'est pas un upgrade.
type RejectReason int

const (
	RejectNone RejectReason = iota
	RejectBetterQuality
	RejectBetterRevision
	RejectQualityCutoff
	RejectCustomFormatScore
	RejectCustomFormatCutoff
	RejectMinCustomFormatScore
	RejectUpgradesNotAllowed
	RejectScoreDrop
)

var rejectNames = [...]string{"aucun (upgrade accepté)", "meilleure qualité déjà présente", "meilleure révision déjà présente",
	"cutoff de qualité atteint", "score de formats non amélioré", "cutoff de formats atteint",
	"gain de score inférieur au minimum", "upgrades non autorisés par le profil", "baisse de score de formats non tolérée"}

func (r RejectReason) String() string { return rejectNames[r] }

func (p *Profile) compareQuality(a, b int) int {
	ia, ib := p.Rank(a), p.Rank(b)
	switch {
	case ia > ib:
		return 1
	case ia < ib:
		return -1
	}
	return 0
}

func isRevisionUpgrade(cur, next QualityModel) bool {
	return cur.ID == next.ID && next.Revision.compare(cur.Revision) > 0
}

// QualityCutoffNotMet : la qualité actuelle est sous le cutoff du profil (ou un proper améliore la même qualité).
func (p *Profile) QualityCutoffNotMet(cur QualityModel, next *QualityModel) bool {
	cutoff := p.Cutoff
	if !p.UpgradeAllowed {
		cutoff = p.firstAllowedQualityID()
	}
	if p.compareQuality(cur.ID, cutoff) < 0 {
		return true
	}
	return next != nil && isRevisionUpgrade(cur, *next)
}

func (p *Profile) customFormatCutoffNotMet(curFormats []int) bool {
	cutoff := p.MinFormatScore
	if p.UpgradeAllowed {
		cutoff = p.CutoffFormatScore
	}
	return p.Score(curFormats) < cutoff
}

// CutoffNotMet : le fichier actuel peut encore être amélioré (qualité ou score de formats sous le cutoff).
func (p *Profile) CutoffNotMet(cur QualityModel, curFormats []int, next *QualityModel) bool {
	return p.QualityCutoffNotMet(cur, next) || p.customFormatCutoffNotMet(curFormats)
}

// SameDefinition : aucune des deux qualités ne passe devant l'autre dans le profil.
func (p *Profile) SameDefinition(a, b int) bool { return p.compareQuality(a, b) == 0 }

// ScoreFirst : le profil utilise la règle « score d'abord » avec ses deux seuils.
func (p *Profile) ScoreFirst() bool { return p.DownGap > 0 || p.UpGap != 0 || p.Floor > 0 }

// Replaces dit si la qualité et le score « next » l'emportent sur « cur » selon les deux seuils : descendre de qualité
// demande un gain d'au moins DownGap (et jamais sous Floor), monter demande une variation d'au moins UpGap, et à qualité
// égale le meilleur score gagne.
func (p *Profile) Replaces(curID, curScore, nextID, nextScore int) bool {
	d := nextScore - curScore
	switch q := p.compareQuality(nextID, curID); {
	case q < 0:
		return p.DownGap > 0 && d >= p.DownGap && !(p.resolutions[curID] >= p.Floor && p.resolutions[nextID] < p.Floor)
	case q > 0:
		// sortir d'une définition sous le plancher passe toujours (on n'y redescend jamais), sauf à perdre plus de la moitié des points
		if p.resolutions[curID] < p.Floor && p.resolutions[nextID] >= p.Floor && 2*nextScore >= curScore {
			return true
		}
		return d >= p.UpGap
	}
	return d > 0
}

// gapUpgrade : Replaces, avec les plafonds du profil et l'écart minimal pour un simple gain de score.
func (p *Profile) gapUpgrade(s Settings, cur QualityModel, curScore int, next QualityModel, nextScore int) RejectReason {
	if !p.UpgradeAllowed {
		return RejectUpgradesNotAllowed
	}
	q, d := p.compareQuality(next.ID, cur.ID), nextScore-curScore
	if rev := next.Revision.compare(cur.Revision); q == 0 && s.PreferPropers && rev != 0 && cur.ID == next.ID && d >= 0 {
		if rev > 0 {
			return RejectNone
		}
		return RejectBetterRevision
	}
	if !p.Replaces(cur.ID, curScore, next.ID, nextScore) {
		switch {
		case q < 0:
			return RejectBetterQuality
		case q > 0:
			return RejectScoreDrop
		}
		return RejectCustomFormatScore
	}
	if q > 0 && p.compareQuality(cur.ID, p.Cutoff) < 0 { // qualité voulue pas encore atteinte
		return RejectNone
	}
	switch {
	case curScore >= p.CutoffFormatScore:
		return RejectCustomFormatCutoff
	case d <= 0:
		return RejectQualityCutoff
	case q >= 0 && d < p.MinUpgradeFormatScore:
		return RejectMinCustomFormatScore
	}
	return RejectNone
}

// IsUpgradable décide si `next` remplace `cur` ; RejectNone signifie « oui ».
func (p *Profile) IsUpgradable(s Settings, cur QualityModel, curFormats []int, next QualityModel, nextFormats []int) RejectReason {
	if p.ScoreFirst() {
		return p.gapUpgrade(s, cur, p.Score(curFormats), next, p.Score(nextFormats))
	}
	qualityCompare := p.compareQuality(next.ID, cur.ID)
	revisionCompare := next.Revision.compare(cur.Revision)
	// deux sources différentes jugées égales : un REPACK de l'une ne dit rien de l'autre
	if p.QualityMode != ModeExact && next.ID != cur.ID {
		revisionCompare = 0
	}
	if s.NoScoreDrop {
		// plancher de la variation de score : 0, ou la différence minimale du profil si elle est négative
		floor := min(p.MinUpgradeFormatScore, 0)
		if p.Score(nextFormats)-p.Score(curFormats) < floor && (qualityCompare > 0 || revisionCompare > 0) {
			return RejectScoreDrop
		}
	}
	if qualityCompare > 0 && p.QualityCutoffNotMet(cur, &next) {
		return RejectNone
	}
	if qualityCompare < 0 {
		return RejectBetterQuality
	}
	if s.PreferPropers && revisionCompare > 0 {
		return RejectNone
	}
	if !p.UpgradeAllowed {
		return RejectUpgradesNotAllowed
	}
	if s.PreferPropers && revisionCompare < 0 {
		return RejectBetterRevision
	}
	if qualityCompare > 0 {
		return RejectQualityCutoff
	}
	curScore, nextScore := p.Score(curFormats), p.Score(nextFormats)
	// à score égal, une meilleure source reste une mise à niveau si le profil n'exige aucun gain
	if p.QualityMode != ModeExact && nextScore == curScore && p.MinUpgradeFormatScore <= 0 && p.Index(next.ID) > p.Index(cur.ID) {
		return RejectNone
	}
	if nextScore <= curScore {
		return RejectCustomFormatScore
	}
	if curScore >= p.CutoffFormatScore {
		return RejectCustomFormatCutoff
	}
	if nextScore < curScore+p.MinUpgradeFormatScore {
		return RejectMinCustomFormatScore
	}
	return RejectNone
}
