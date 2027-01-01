// Package notify delivers rule-triggered notifications through the configured
// outbound channels (webhook, ntfy). It depends only on the standard library
// and internal/model.
//
// Channel note (see docs/CONTRACT.md §3.6):
//
// The contract originally describes ntfy as "POST <url>/<topic> with body=message
// and Header Title". HTTP header values cannot safely carry non-ASCII (e.g.
// Chinese titles) without RFC 2047 encoding, so this implementation uses ntfy's
// JSON publish mode instead: POST <ntfy_url> with body
// {"topic":...,"title":...,"message":...,"tags":["iot"]} and
// "Authorization: Bearer <token>" when a token is configured. UTF-8 titles are
// carried inside the JSON body, which is safe.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"firerouter-iot/internal/model"
)

const defaultTimeout = 8 * time.Second

// Notifier sends notifications to all configured channels. Settings are read
// live through getSettings on every send, so runtime setting changes take
// effect without restarting.
type Notifier struct {
	getSettings func() model.NotifySettings
	logger      *slog.Logger
}

// New constructs a Notifier. getSettings may be nil (defaults to disabled).
func New(getSettings func() model.NotifySettings, logger *slog.Logger) *Notifier {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Notifier{getSettings: getSettings, logger: logger}
}

// Send delivers msg to every configured channel.
func (n *Notifier) Send(ctx context.Context, msg model.Notification) ([]model.NotifyResult, error) {
	return n.SendChannel(ctx, "", msg)
}

// Test sends a manual test message through the requested channel ("" = all
// configured channels). It shares the same disabled / not-configured checks.
func (n *Notifier) Test(ctx context.Context, channel, title, message string) ([]model.NotifyResult, error) {
	msg := model.Notification{Title: title, Message: message, TS: time.Now().UnixMilli()}
	return n.SendChannel(ctx, channel, msg)
}

// SendChannel delivers msg to the requested channel. channel="" means all
// configured channels; "webhook" and "ntfy" select a single channel.
func (n *Notifier) SendChannel(ctx context.Context, channel string, msg model.Notification) ([]model.NotifyResult, error) {
	settings := model.NotifySettings{}
	if n.getSettings != nil {
		settings = n.getSettings()
	}
	if !settings.Enabled {
		return nil, errors.New("notifications disabled")
	}

	webhookConfigured := strings.TrimSpace(settings.WebhookURL) != ""
	ntfyConfigured := strings.TrimSpace(settings.NtfyURL) != "" && strings.TrimSpace(settings.NtfyTopic) != ""

	type target struct {
		name string
		// present=false means the requested channel is not configured.
		present bool
	}
	var targets []target
	switch channel {
	case "":
		if !webhookConfigured && !ntfyConfigured {
			return nil, errors.New("no notification channel configured")
		}
		if webhookConfigured {
			targets = append(targets, target{"webhook", true})
		}
		if ntfyConfigured {
			targets = append(targets, target{"ntfy", true})
		}
	case "webhook":
		targets = append(targets, target{"webhook", webhookConfigured})
	case "ntfy":
		targets = append(targets, target{"ntfy", ntfyConfigured})
	default:
		return nil, fmt.Errorf("unknown channel %q", channel)
	}

	timeout := defaultTimeout
	if settings.TimeoutSec > 0 {
		timeout = time.Duration(settings.TimeoutSec) * time.Second
	}
	client := &http.Client{Timeout: timeout}

	results := make([]model.NotifyResult, 0, len(targets))
	failed := 0
	for _, t := range targets {
		if !t.present {
			results = append(results, model.NotifyResult{Channel: t.name, OK: false, Detail: "not configured"})
			continue
		}
		var res model.NotifyResult
		if t.name == "webhook" {
			res = n.sendWebhook(ctx, client, settings, msg)
		} else {
			res = n.sendNtfy(ctx, client, settings, msg)
		}
		results = append(results, res)
		if !res.OK {
			failed++
		}
	}

	var err error
	if failed > 0 {
		err = fmt.Errorf("%d/%d notification channel(s) failed", failed, len(results))
	}
	return results, err
}

// sendWebhook POSTs the JSON payload to the configured webhook URL.
func (n *Notifier) sendWebhook(ctx context.Context, client *http.Client, settings model.NotifySettings, msg model.Notification) model.NotifyResult {
	payload := map[string]any{
		"title":   msg.Title,
		"message": msg.Message,
		"source":  "firerouter-iot",
		"rule_id": msg.RuleID,
		"ts":      msg.TS,
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(settings.WebhookURL), bytes.NewReader(body))
	if err != nil {
		return model.NotifyResult{Channel: "webhook", OK: false, Detail: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return model.NotifyResult{Channel: "webhook", OK: false, Detail: err.Error()}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fragment := readFragment(resp.Body)
		return model.NotifyResult{
			Channel: "webhook",
			OK:      false,
			Detail:  fmt.Sprintf("HTTP %d: %s", resp.StatusCode, fragment),
		}
	}
	return model.NotifyResult{Channel: "webhook", OK: true}
}

// sendNtfy publishes to ntfy in JSON mode (UTF-8 safe title/message).
func (n *Notifier) sendNtfy(ctx context.Context, client *http.Client, settings model.NotifySettings, msg model.Notification) model.NotifyResult {
	payload := map[string]any{
		"topic":   strings.TrimSpace(settings.NtfyTopic),
		"title":   msg.Title,
		"message": msg.Message,
		"tags":    []string{"iot"},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(settings.NtfyURL), bytes.NewReader(body))
	if err != nil {
		return model.NotifyResult{Channel: "ntfy", OK: false, Detail: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	if token := strings.TrimSpace(settings.NtfyToken); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return model.NotifyResult{Channel: "ntfy", OK: false, Detail: err.Error()}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fragment := readFragment(resp.Body)
		return model.NotifyResult{
			Channel: "ntfy",
			OK:      false,
			Detail:  fmt.Sprintf("HTTP %d: %s", resp.StatusCode, fragment),
		}
	}
	return model.NotifyResult{Channel: "ntfy", OK: true}
}

// readFragment reads at most 200 characters of a response body for diagnostics.
func readFragment(r io.Reader) string {
	limited := io.LimitReader(r, 200)
	b, err := io.ReadAll(limited)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
