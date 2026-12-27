package mediainfo

import "testing"

const sample = `{"media":{"track":[
 {"@type":"General","Duration":"1384.9"},
 {"@type":"Video","Format":"HEVC","BitDepth":"10","Width":"1920","Height":"1080","Encoded_Library_Name":"x265","HDR_Format":"Dolby Vision / SMPTE ST 2086","HDR_Format_Compatibility":"HDR10"},
 {"@type":"Audio","Format":"E-AC-3","Format_AdditionalFeatures":"JOC","Channels":"6","ChannelLayout":"L R C LFE Ls Rs","Language":"ja"},
 {"@type":"Audio","Format":"AAC","Channels":"2","Language":"fr"},
 {"@type":"Text","Language":"fr"}]}}`

func TestParse(t *testing.T) {
	i, err := Parse([]byte(sample), "")
	if err != nil {
		t.Fatal(err)
	}
	want := Info{VideoCodec: "x265", VideoBitDepth: 10, VideoDynamicRangeType: "DV HDR10", AudioCodec: "EAC3 Atmos", AudioChannels: "5.1",
		AudioLanguages: "jpn/fre", Subtitles: "fre", Resolution: "1920x1080", RunTime: "23:04"}
	if *i != want {
		t.Fatalf("obtenu %+v\nattendu %+v", *i, want)
	}
	// le nom de scène départage h264/x264 comme dans Sonarr
	avc := `{"media":{"track":[{"@type":"General"},{"@type":"Video","Format":"AVC"}]}}`
	for scene, codec := range map[string]string{"Film.1080p.x264-GRP": "x264", "Film.1080p.H264-GRP": "h264", "": "h264"} {
		if i, _ := Parse([]byte(avc), scene); i.VideoCodec != codec {
			t.Errorf("scène %q : %s, attendu %s", scene, i.VideoCodec, codec)
		}
	}
	if _, err := Parse([]byte(`{"media":{"track":[{"@type":"General"}]}}`), ""); err == nil {
		t.Error("fichier sans vidéo : erreur attendue")
	}
	if _, err := Parse([]byte("pas du json"), ""); err == nil {
		t.Error("JSON invalide")
	}
}
