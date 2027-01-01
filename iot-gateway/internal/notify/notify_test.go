package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"firerouter-iot/internal/model"
)

func enabledSettings(webhook, ntfyURL, topic, token string, timeoutSec int) model.NotifySettings {
	return model.NotifySettings{
		Enabled:    true,
		WebhookURL: webhook,
		NtfyURL:    ntfyURL,
		NtfyTopic:  topic,
		NtfyToken:  token,
		TimeoutSec: timeoutSec,
	}
}

func TestSendWebhookOK(t *testing.T) {
	var gotMethod, gotCT, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotCT = r.Header.Get("Content-Type")
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n := New(func() model.NotifySettings {
		return enabledSettings(srv.URL, "", "", "", 8)
	}, nil)

	results, err := n.Send(context.Background(), model.Notification{Title: "高温", Message: "30°C", RuleID: "rule-1", TS: 1700000000000})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 || !results[0].OK {
		t.Fatalf("unexpected results: %+v", results)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q", gotMethod)
	}
	if gotCT != "application/json" {
		t.Errorf("content-type = %q", gotCT)
	}
	if gotAuth != "" {
		t.Errorf("webhook must not carry auth, got %q", gotAuth)
	}
	if gotBody["title"] != "高温" || gotBody["message"] != "30°C" {
		t.Errorf("body title/message = %v/%v", gotBody["title"], gotBody["message"])
	}
	if gotBody["source"] != "firerouter-iot" {
		t.Errorf("source = %v", gotBody["source"])
	}
	if gotBody["rule_id"] != "rule-1" || gotBody["ts"].(float64) != 1700000000000 {
		t.Errorf("rule_id/ts = %v/%v", gotBody["rule_id"], gotBody["ts"])
	}
}

func TestSendWebhookNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom body"))
	}))
	defer srv.Close()

	n := New(func() model.NotifySettings {
		return enabledSettings(srv.URL, "", "", "", 8)
	}, nil)

	results, err := n.Send(context.Background(), model.Notification{Title: "t", Message: "m"})
	if err == nil {
		t.Fatal("expected error on non-2xx")
	}
	if len(results) != 1 || results[0].OK {
		t.Fatalf("unexpected results: %+v", results)
	}
	if !strings.Contains(results[0].Detail, "500") || !strings.Contains(results[0].Detail, "boom") {
		t.Errorf("detail = %q", results[0].Detail)
	}
}

func TestNtfyJSONModeAndAuth(t *testing.T) {
	var gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n := New(func() model.NotifySettings {
		return enabledSettings("", srv.URL, "alerts", "secret-token", 8)
	}, nil)

	results, err := n.Send(context.Background(), model.Notification{Title: "温度告警", Message: "机箱过热", RuleID: "rule-2"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 || !results[0].OK {
		t.Fatalf("unexpected results: %+v", results)
	}
	if gotAuth != "Bearer secret-token" {
		t.Errorf("auth = %q", gotAuth)
	}
	if gotBody["topic"] != "alerts" || gotBody["title"] != "温度告警" || gotBody["message"] != "机箱过热" {
		t.Errorf("body = %v", gotBody)
	}
	tags, _ := gotBody["tags"].([]any)
	if len(tags) != 1 || tags[0] != "iot" {
		t.Errorf("tags = %v", gotBody["tags"])
	}
}

func TestNtfyNoTokenNoAuthHeader(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n := New(func() model.NotifySettings {
		return enabledSettings("", srv.URL, "alerts", "", 8)
	}, nil)

	results, err := n.Send(context.Background(), model.Notification{Title: "t", Message: "m"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotAuth != "" {
		t.Errorf("expected no auth header, got %q", gotAuth)
	}
	if !results[0].OK {
		t.Errorf("result = %+v", results[0])
	}
}

func TestDisabled(t *testing.T) {
	n := New(func() model.NotifySettings {
		return model.NotifySettings{Enabled: false, WebhookURL: "http://x"}
	}, nil)

	_, err := n.Send(context.Background(), model.Notification{Title: "t", Message: "m"})
	if err == nil || err.Error() != "notifications disabled" {
		t.Fatalf("error = %v", err)
	}
	_, err = n.Test(context.Background(), "", "t", "m")
	if err == nil || err.Error() != "notifications disabled" {
		t.Fatalf("test error = %v", err)
	}
}

func TestNoChannelConfigured(t *testing.T) {
	n := New(func() model.NotifySettings {
		return model.NotifySettings{Enabled: true}
	}, nil)

	_, err := n.Send(context.Background(), model.Notification{Title: "t", Message: "m"})
	if err == nil || err.Error() != "no notification channel configured" {
		t.Fatalf("error = %v", err)
	}
}

func TestRequestedChannelNotConfigured(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	n := New(func() model.NotifySettings {
		return enabledSettings(srv.URL, "", "", "", 8)
	}, nil)

	results, err := n.SendChannel(context.Background(), "ntfy", model.Notification{Title: "t", Message: "m"})
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if len(results) != 1 || results[0].Channel != "ntfy" || results[0].OK || results[0].Detail != "not configured" {
		t.Fatalf("unexpected results: %+v", results)
	}
}

func TestUnknownChannel(t *testing.T) {
	n := New(func() model.NotifySettings {
		return enabledSettings("http://x", "", "", "", 8)
	}, nil)
	_, err := n.SendChannel(context.Background(), "sms", model.Notification{})
	if err == nil || !strings.Contains(err.Error(), "unknown channel") {
		t.Fatalf("error = %v", err)
	}
}

func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()

	n := New(func() model.NotifySettings {
		return enabledSettings(srv.URL, "", "", "", 1)
	}, nil)

	start := time.Now()
	results, err := n.Send(context.Background(), model.Notification{Title: "t", Message: "m"})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("elapsed = %v", elapsed)
	}
	if len(results) != 1 || results[0].OK {
		t.Fatalf("unexpected results: %+v", results)
	}
	if !strings.Contains(results[0].Detail, "timeout") && !strings.Contains(results[0].Detail, "deadline exceeded") {
		t.Errorf("detail = %q", results[0].Detail)
	}
}

func TestTestMultiChannel(t *testing.T) {
	hits := 0
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	defer srv1.Close()
	defer srv2.Close()

	n := New(func() model.NotifySettings {
		return enabledSettings(srv1.URL, srv2.URL, "alerts", "", 8)
	}, nil)

	results, err := n.Test(context.Background(), "", "测试标题", "hello")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 2 || hits != 2 {
		t.Fatalf("results=%+v hits=%d", results, hits)
	}
	for _, r := range results {
		if !r.OK {
			t.Errorf("result = %+v", r)
		}
	}
}

func TestPartialFailureReturnsError(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer okSrv.Close()
	defer badSrv.Close()

	n := New(func() model.NotifySettings {
		return enabledSettings(okSrv.URL, badSrv.URL, "alerts", "", 8)
	}, nil)

	results, err := n.Send(context.Background(), model.Notification{Title: "t", Message: "m"})
	if err == nil {
		t.Fatal("expected partial failure error")
	}
	if len(results) != 2 {
		t.Fatalf("results = %+v", results)
	}
	if results[0].OK == results[1].OK {
		t.Errorf("expected one OK one failed: %+v", results)
	}
}
