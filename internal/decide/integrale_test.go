package decide

import "testing"

func TestIntegraleAvecAnnee(t *testing.T) {
	for _, title := range []string{"The.Musketeers.2014.iNTEGRALE.VFF.1080p.10bit.WEBRip.x265-Jarod", "Channel.Zero.2016.iNTEGRALE.MULTi.VFF.1080p.WEB.H264-REDISDEAD", "Titre (2016) Integrale 1080p"} {
		if _, all, _, ok := multiSeason(title); !ok || !all {
			t.Errorf("%s : pas reconnu comme intégrale", title)
		}
	}
	if _, _, _, ok := multiSeason("[Groupe] Titre - 2014 - 05 complete"); ok {
		t.Error("un épisode numéroté n'est pas une intégrale")
	}
}
