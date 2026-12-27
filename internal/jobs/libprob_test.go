package jobs

import (
	"testing"

	"mediahub/internal/config"
	"mediahub/internal/grab"
)

// Une bibliothèque sur un simple dossier du disque système (library_no_mount) n'est pas refusée faute de point de montage.
func TestLibraryProblemNoMount(t *testing.T) {
	cfg := &config.Config{}
	cfg.Automation.Mode = grab.ModeLive
	cfg.Automation.LibraryRoot = t.TempDir()
	cfg.Automation.LibraryNoMount = true
	if pb := LibraryProblem(cfg); pb != "" {
		t.Errorf("dossier simple accepté, obtenu %q", pb)
	}
}
