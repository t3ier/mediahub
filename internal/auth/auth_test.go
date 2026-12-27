package auth

import (
	"strings"
	"testing"
	"time"
)

func TestHashAndVerify(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$") {
		t.Fatalf("format inattendu: %s", h)
	}
	if !VerifyPassword("correct horse", h) {
		t.Fatal("bon mot de passe refusé")
	}
	if VerifyPassword("wrong horse", h) {
		t.Fatal("mauvais mot de passe accepté")
	}
	h2, _ := HashPassword("correct horse")
	if h == h2 {
		t.Fatal("deux hachages identiques : sel non aléatoire")
	}
}

func TestHashRejectsShortPassword(t *testing.T) {
	if _, err := HashPassword("court"); err == nil {
		t.Fatal("mot de passe trop court accepté")
	}
}

func TestVerifyRejectsMalformedAndAbusiveHashes(t *testing.T) {
	for _, bad := range []string{
		"", "plain", "$argon2id$v=19$m=1,t=1,p=1$abc", "$bcrypt$x$y$z$w$v",
		"$argon2id$v=19$m=999999999,t=2,p=1$c2FsdA$aGFzaA", // mémoire démesurée (anti-DoS)
	} {
		if VerifyPassword("x", bad) {
			t.Fatalf("hachage invalide accepté: %q", bad)
		}
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3, 50*time.Millisecond)
	for i := 0; i < 3; i++ {
		if !l.Allowed("ip") {
			t.Fatalf("bloqué trop tôt à l'essai %d", i)
		}
		l.Fail("ip")
	}
	if l.Allowed("ip") {
		t.Fatal("pas de blocage après 3 échecs")
	}
	if !l.Allowed("autre") {
		t.Fatal("blocage d'une autre clé")
	}
	time.Sleep(70 * time.Millisecond)
	if !l.Allowed("ip") {
		t.Fatal("blocage non levé après la fenêtre")
	}
	l.Fail("ip")
	l.Reset("ip")
	if !l.Allowed("ip") {
		t.Fatal("Reset sans effet")
	}
}

func TestTokenIsRandomAndHex(t *testing.T) {
	a, b := Token(16), Token(16)
	if a == b || len(a) != 32 {
		t.Fatalf("jetons: %q %q", a, b)
	}
}
