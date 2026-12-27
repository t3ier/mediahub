package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaults(t *testing.T) {
	c, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8080" || c.DataDir != "./data" || c.Backup.Keep != 7 || *c.Backup.Hour != 3 {
		t.Fatalf("valeurs par défaut: %+v", c)
	}
}

func TestExplicitHourZeroIsKept(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(p, []byte("backup:\n  hour: 0\n  keep: 3\n"), 0o600)
	c, err := Load(p)
	if err != nil || *c.Backup.Hour != 0 || c.Backup.Keep != 3 {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestInvalidHourRejected(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(p, []byte("backup:\n  hour: 25\n"), 0o600)
	if _, err := Load(p); err == nil {
		t.Fatal("heure invalide acceptée")
	}
}

func TestWebhookFileTakesPrecedence(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, "hook")
	os.WriteFile(f, []byte("https://example.invalid/hook\n"), 0o600)
	c, _ := Load("")
	c.Notify.DiscordWebhook = "https://inline.invalid"
	c.Notify.DiscordWebhookFile = f
	u, err := c.DiscordWebhookURL()
	if err != nil || u != "https://example.invalid/hook" {
		t.Fatalf("%q %v", u, err)
	}
}

// Une configuration existante qui porte encore des clés retirées démarre toujours.
func TestRemovedKeyStillLoads(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(p, []byte("automation:\n  replaced_retention_days: 7\n  library_root: /srv/media\nupdate:\n  token_expires: \"2027-01-01\"\n"), 0o600)
	c, err := Load(p)
	if err != nil || c.Automation.LibraryRoot != "/srv/media" {
		t.Fatalf("%+v %v", c, err)
	}
}
