package importer

import (
	"os"
	"path/filepath"
	"testing"
)

// Un film livré sans extension (cas réel : World War Z) est reconnu à son contenu et rangé en .mkv, nom entier gardé.
func TestImportVideoSansExtension(t *testing.T) {
	root := t.TempDir()
	name := "World.War.Z.2013.MULTI.VFF.1080P.BLURAY.AC3.x265-P4TRi0T"
	src := filepath.Join(root, "dl", name)
	_ = os.MkdirAll(src, 0o755)
	if err := os.WriteFile(filepath.Join(src, name), append([]byte("\x1a\x45\xdf\xa3"), make([]byte, 64)...), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := ImportMovie(MovieInput{ContentPath: src, MovieDir: filepath.Join(root, "lib"), StagingDir: filepath.Join(root, "st"), MinBytes: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got := filepath.Base(res.Dest); got != name+".mkv" {
		t.Fatalf("destination : %s", got)
	}
}
