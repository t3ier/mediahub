package parser

// sonarrQualityIDs : identifiants de qualité de Sonarr 4 (vérifiés sur l'export : WEBDL-720p=5, WEBRip-1080p=15).
var sonarrQualityIDs = map[string]int{
	"Unknown": 0, "SDTV": 1, "DVD": 2, "WEBDL-1080p": 3, "HDTV-720p": 4, "WEBDL-720p": 5, "Bluray-720p": 6,
	"Bluray-1080p": 7, "WEBDL-480p": 8, "HDTV-1080p": 9, "Raw-HD": 10, "WEBRip-480p": 12, "WEBRip-720p": 14,
	"WEBRip-1080p": 15, "HDTV-2160p": 16, "WEBRip-2160p": 17, "WEBDL-2160p": 18, "Bluray-2160p": 19,
	"Bluray-1080p Remux": 20, "Bluray-2160p Remux": 21, "Bluray-480p": 13, "Bluray-576p": 22,
}

// SonarrQualityID renvoie l'identifiant Sonarr d'une qualité parsée.
func SonarrQualityID(q Quality) int { return sonarrQualityIDs[q.Name] }
