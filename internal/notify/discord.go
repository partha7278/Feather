package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// discordMaxContent is Discord's limit on a message, in characters. A longer
// one is rejected outright, so it is cut instead.
const discordMaxContent = 2000

// Discord posts plain messages to a Discord channel webhook. Discord rejects
// the JSON event Webhook sends — it wants a "content" field — so it gets its
// own client.
type Discord struct {
	url    string
	client *http.Client
}

// NewDiscord builds a Discord client. It returns nil when no URL is set.
func NewDiscord(webhookURL string) *Discord {
	webhookURL = strings.TrimSpace(webhookURL)
	if webhookURL == "" {
		return nil
	}
	return &Discord{url: webhookURL, client: &http.Client{Timeout: 10 * time.Second}}
}

// Send posts one message. Unlike Webhook.Notify it reports failure, so that the
// caller can try again later. The error never contains the webhook URL, which
// is a credential.
func (d *Discord) Send(ctx context.Context, content string) error {
	if d == nil {
		return nil
	}
	if runes := []rune(content); len(runes) > discordMaxContent {
		content = string(runes[:discordMaxContent-1]) + "…"
	}
	body, err := json.Marshal(map[string]any{
		"content": content,
		// An instance named "@everyone" must not ping the whole server.
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	if err != nil {
		return err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, d.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("building the Discord request: %s", safeDeliveryError(d.url, err))
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "feather")

	response, err := d.client.Do(request)
	if err != nil {
		return fmt.Errorf("posting to Discord: %s", safeDeliveryError(d.url, err))
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode >= 300 {
		return fmt.Errorf("%s rejected the message with status %d", hostOf(d.url), response.StatusCode)
	}
	return nil
}
