// Package auth fournit le hachage des mots de passe (argon2id), des jetons aléatoires
// et une limitation simple des tentatives de connexion.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// Paramètres argon2id (OWASP : m=19 Mio, t=2, p=1). Faible empreinte mémoire : l'objectif est < 100 Mo.
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	saltLen      = 16
)

func HashPassword(pw string) (string, error) {
	if len(pw) < 8 {
		return "", errors.New("le mot de passe doit contenir au moins 8 caractères")
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func VerifyPassword(pw, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version, m, t, p int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	if m > 256*1024 || t > 10 || p > 8 { // borne anti-DoS sur un hachage altéré
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, uint32(t), uint32(m), uint8(p), uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// DummyVerify consomme le même temps qu'une vérification réelle (utilisateur inconnu).
func DummyVerify() {
	salt := make([]byte, saltLen)
	argon2.IDKey([]byte("dummy"), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
}

// Token renvoie n octets aléatoires encodés en hexadécimal.
func Token(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // pas de source d'aléa : impossible de continuer en sécurité
	}
	return hex.EncodeToString(b)
}

// Equal compare deux chaînes en temps constant.
func Equal(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Limiter limite les échecs de connexion par clé (adresse IP) sur une fenêtre glissante.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	fails  map[string][]time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{max: max, window: window, fails: map[string][]time.Time{}}
}

func (l *Limiter) recent(key string, now time.Time) []time.Time {
	var keep []time.Time
	for _, t := range l.fails[key] {
		if now.Sub(t) < l.window {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(l.fails, key)
	} else {
		l.fails[key] = keep
	}
	return keep
}

// Allowed indique si la clé peut encore tenter une connexion.
// Take compte l'essai avant qu'il ait lieu : des demandes simultanées ne passent pas toutes avant le premier échec.
// Un essai réussi se rend par Reset.
func (l *Limiter) Take(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.fails) > 10000 { // adresses vues une seule fois
		for k := range l.fails {
			l.recent(k, now)
		}
	}
	if len(l.recent(key, now)) >= l.max {
		return false
	}
	l.fails[key] = append(l.fails[key], now)
	return true
}

func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}
