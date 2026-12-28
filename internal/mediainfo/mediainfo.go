// Package mediainfo lit les caractéristiques techniques d'un fichier vidéo avec l'outil `mediainfo` et les
// met en forme comme Sonarr/Radarr (MediaInfoFormatter) : ces valeurs servent à nommer les fichiers.
package mediainfo

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Info est le résultat formaté.
type Info struct {
	VideoCodec            string // x264, h264, x265, h265, AV1…
	VideoBitDepth         int
	VideoDynamicRangeType string // « HDR10 », « DV HDR10 »…
	AudioCodec            string // AAC, AC3, EAC3, EAC3 Atmos, Opus…
	AudioChannels         string // « 2.0 », « 5.1 »
	AudioLanguages        string // codes ISO 639-2 séparés par « / » (ordre des pistes)
	AudioUntagged         bool   // au moins une piste audio sans langue : impossible d'affirmer qu'une langue manque
	Subtitles             string
	Resolution            string // « 1920x1080 »
	RunTime               string // « 23:04 »
}

type raw struct {
	Media struct {
		Track []map[string]any `json:"track"`
	} `json:"media"`
}

// Read exécute mediainfo sur le fichier. sceneName aide à départager x264/h264 comme le fait Sonarr.
func Read(ctx context.Context, path, sceneName string) (*Info, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "mediainfo", "--Output=JSON", "--Language=raw", path).Output()
	if err != nil {
		return nil, fmt.Errorf("mediainfo: %w", err)
	}
	return Parse(out, sceneName)
}

func s(t map[string]any, k string) string {
	if v, ok := t[k]; ok {
		return strings.TrimSpace(fmt.Sprint(v))
	}
	return ""
}

// Parse formate la sortie JSON de `mediainfo --Output=JSON`.
func Parse(jsonOut []byte, sceneName string) (*Info, error) {
	var r raw
	if err := json.Unmarshal(jsonOut, &r); err != nil {
		return nil, fmt.Errorf("sortie mediainfo illisible: %w", err)
	}
	info := &Info{}
	var audios []map[string]any
	var subs []string
	var video map[string]any
	var general map[string]any
	for _, t := range r.Media.Track {
		switch s(t, "@type") {
		case "General":
			general = t
		case "Video":
			if video == nil {
				video = t
			}
		case "Audio":
			audios = append(audios, t)
		case "Text":
			if l := s(t, "Language"); l != "" {
				subs = append(subs, iso3(l))
			}
		}
	}
	if video == nil {
		return nil, fmt.Errorf("aucune piste vidéo")
	}
	info.VideoCodec = videoCodec(video, sceneName)
	if n, err := strconv.Atoi(s(video, "BitDepth")); err == nil {
		info.VideoBitDepth = n
	}
	info.VideoDynamicRangeType = dynamicRange(video)
	info.Resolution = s(video, "Width") + "x" + s(video, "Height")
	if d, err := strconv.ParseFloat(s(general, "Duration"), 64); err == nil {
		sec := int(d) // Sonarr tronque la durée (mesuré : l'arrondi donnait +1 s sur 40 % des fichiers)
		if sec >= 3600 {
			info.RunTime = fmt.Sprintf("%d:%02d:%02d", sec/3600, sec%3600/60, sec%60)
		} else {
			info.RunTime = fmt.Sprintf("%d:%02d", sec/60, sec%60)
		}
	}
	if len(audios) > 0 {
		a := audios[0] // la première piste audio, comme Sonarr
		info.AudioCodec = audioCodec(a)
		info.AudioChannels = audioChannels(a)
		var langs []string
		for _, t := range audios {
			if l := s(t, "Language"); l != "" {
				langs = append(langs, iso3(l))
			} else {
				info.AudioUntagged = true
			}
		}
		info.AudioLanguages = strings.Join(langs, "/")
	}
	info.Subtitles = strings.Join(subs, "/")
	return info, nil
}

func videoCodec(v map[string]any, scene string) string {
	format := s(v, "Format")
	lib := strings.ToLower(s(v, "Encoded_Library_Name") + " " + s(v, "Encoded_Library"))
	sc := strings.ToLower(scene)
	switch format {
	case "AVC":
		switch {
		case strings.Contains(sc, "h264") || strings.Contains(sc, "h.264"):
			return "h264"
		case strings.Contains(sc, "x264"):
			return "x264"
		case strings.Contains(lib, "x264"):
			return "x264"
		}
		return "h264"
	case "HEVC":
		switch {
		case strings.Contains(sc, "h265") || strings.Contains(sc, "h.265"):
			return "h265"
		case strings.Contains(sc, "x265"):
			return "x265"
		case strings.Contains(lib, "x265"):
			return "x265"
		}
		return "h265"
	case "MPEG-4 Visual":
		if strings.Contains(sc, "xvid") || strings.Contains(lib, "xvid") {
			return "XviD"
		}
		if strings.Contains(sc, "divx") {
			return "DivX"
		}
		return "MPEG-4"
	case "VP9":
		return "VP9"
	case "AV1":
		return "AV1"
	case "MPEG Video":
		return "MPEG2"
	}
	return format
}

func dynamicRange(v map[string]any) string {
	hdr := s(v, "HDR_Format") + "/" + s(v, "HDR_Format_Compatibility") + "/" + s(v, "transfer_characteristics")
	var parts []string
	if strings.Contains(hdr, "Dolby Vision") {
		parts = append(parts, "DV")
	}
	switch {
	case strings.Contains(hdr, "HDR10+"):
		parts = append(parts, "HDR10Plus")
	case strings.Contains(hdr, "HDR10"):
		parts = append(parts, "HDR10")
	case strings.Contains(hdr, "HLG"):
		parts = append(parts, "HLG")
	case strings.Contains(hdr, "PQ") && len(parts) == 0:
		parts = append(parts, "PQ")
	}
	return strings.Join(parts, " ")
}

func audioCodec(a map[string]any) string {
	format := s(a, "Format")
	add := s(a, "Format_AdditionalFeatures")
	commercial := s(a, "Format_Commercial_IfAny")
	atmos := strings.Contains(add, "JOC") || strings.Contains(commercial, "Atmos") || strings.Contains(add, "Atmos")
	switch format {
	case "AC-3":
		return "AC3"
	case "E-AC-3":
		if atmos {
			return "EAC3 Atmos"
		}
		return "EAC3"
	case "MLP FBA":
		if atmos {
			return "TrueHD Atmos"
		}
		return "TrueHD"
	case "DTS":
		switch {
		case strings.Contains(add, "XLL X"):
			return "DTS-X"
		case strings.Contains(add, "XLL"):
			return "DTS-HD MA"
		case strings.Contains(add, "ES"):
			return "DTS-ES"
		case strings.Contains(add, "XBR"), strings.Contains(add, "HRA"):
			return "DTS-HD HRA"
		}
		return "DTS"
	case "MPEG Audio":
		if s(a, "Format_Profile") == "Layer 3" {
			return "MP3"
		}
		return "MP2"
	case "PCM":
		return "PCM"
	}
	return format
}

func audioChannels(a map[string]any) string {
	n, err := strconv.Atoi(s(a, "Channels"))
	if err != nil || n == 0 {
		return ""
	}
	layout := s(a, "ChannelLayout") + " " + s(a, "ChannelPositions")
	if strings.Contains(layout, "LFE") && n > 1 {
		return fmt.Sprintf("%d.1", n-1)
	}
	return fmt.Sprintf("%d.0", n)
}

// iso3 convertit un code de langue MediaInfo (« ja », « fr », « fre ») en code ISO 639-2 utilisé par Sonarr.
func iso3(l string) string {
	l = strings.ToLower(strings.Split(l, "-")[0])
	if len(l) == 3 {
		return l
	}
	if c, ok := iso2to3[l]; ok {
		return c
	}
	return l
}

var iso2to3 = map[string]string{"ja": "jpn", "en": "eng", "fr": "fre", "de": "ger", "es": "spa", "it": "ita", "pt": "por", "hi": "hin", "ta": "tam",
	"te": "tel", "ko": "kor", "zh": "chi", "ru": "rus", "ar": "ara", "nl": "dut", "pl": "pol", "sv": "swe", "tr": "tur", "th": "tha", "vi": "vie",
	"id": "ind", "he": "heb", "el": "gre", "cs": "cze", "hu": "hun", "no": "nor", "da": "dan", "fi": "fin", "uk": "ukr", "ro": "rum", "bg": "bul", "hr": "hrv"}
