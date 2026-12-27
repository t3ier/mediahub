// Package notify envoie des notifications (webhook Discord).
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Discord envoie des messages vers un webhook Discord. Une instance sans URL est inactive.
type Discord struct {
	URL    string
	Client *http.Client
}

func NewDiscord(webhookURL string) *Discord {
	return &Discord{URL: webhookURL, Client: &http.Client{Timeout: 10 * time.Second}}
}

func (d *Discord) Enabled() bool { return d != nil && d.URL != "" }

// Send publie un message. Le contenu est tronqué à 1900 caractères (limite Discord : 2000).
// L'URL du webhook n'apparaît jamais dans les erreurs renvoyées.
func (d *Discord) Send(ctx context.Context, msg string) error {
	if !d.Enabled() {
		return fmt.Errorf("webhook Discord non configuré")
	}
	if u, err := url.Parse(d.URL); err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("URL de webhook invalide")
	}
	if len(msg) > 1900 {
		msg = msg[:1900]
	}
	body, _ := json.Marshal(map[string]string{"content": msg})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("requête webhook invalide")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.Client.Do(req)
	if err != nil {
		return fmt.Errorf("envoi Discord impossible (réseau)")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("Discord a répondu HTTP %d", resp.StatusCode)
	}
	return nil
}
