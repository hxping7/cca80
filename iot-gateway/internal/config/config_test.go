package config

import (
	"os"
	"path/filepath"
	"testing"
)

// The HTTP console/API must default to loopback: the only public entry is the
// management panel on port 80 (reverse proxy /iot/ -> 127.0.0.1:8090), while
// MQTT must stay reachable on all interfaces for devices.
func TestDefaultHTTPBindLoopback(t *testing.T) {
	d := Default()
	if d.HTTPBind != "127.0.0.1" {
		t.Fatalf("Default().HTTPBind = %q, want 127.0.0.1", d.HTTPBind)
	}
	if d.HTTPPort != 8090 {
		t.Fatalf("Default().HTTPPort = %d, want 8090", d.HTTPPort)
	}
	if d.MQTTBind != "0.0.0.0" || d.MQTTPort != 1883 {
		t.Fatalf("Default() MQTT = %s:%d, want 0.0.0.0:1883", d.MQTTBind, d.MQTTPort)
	}

	dir := t.TempDir()
	// No config file at all -> defaults (loopback HTTP).
	c, err := Load("")
	if err != nil {
		t.Fatalf("Load(\"\"): %v", err)
	}
	if c.HTTPBind != "127.0.0.1" || c.HTTPPort != 8090 {
		t.Fatalf("Load(\"\") HTTP = %s:%d, want 127.0.0.1:8090", c.HTTPBind, c.HTTPPort)
	}
	if c.MQTTBind != "0.0.0.0" || c.MQTTPort != 1883 {
		t.Fatalf("Load(\"\") MQTT = %s:%d, want 0.0.0.0:1883", c.MQTTBind, c.MQTTPort)
	}

	// Config file without http_bind -> loopback default.
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(`{"http_port":8090,"mqtt_bind":"0.0.0.0","mqtt_port":1883}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = Load(p)
	if err != nil {
		t.Fatalf("Load(minimal): %v", err)
	}
	if c.HTTPBind != "127.0.0.1" {
		t.Fatalf("Load(minimal).HTTPBind = %q, want 127.0.0.1", c.HTTPBind)
	}

	// Explicit value in the file is respected (dev override), and env wins.
	if err := os.WriteFile(p, []byte(`{"http_bind":"0.0.0.0","http_port":18090}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = Load(p)
	if err != nil {
		t.Fatalf("Load(explicit): %v", err)
	}
	if c.HTTPBind != "0.0.0.0" || c.HTTPPort != 18090 {
		t.Fatalf("Load(explicit) HTTP = %s:%d, want 0.0.0.0:18090", c.HTTPBind, c.HTTPPort)
	}
	t.Setenv("FIREROUTER_IOT_HTTP_BIND", "127.0.0.1")
	c, err = Load(p)
	if err != nil {
		t.Fatalf("Load(env): %v", err)
	}
	if c.HTTPBind != "127.0.0.1" {
		t.Fatalf("Load(env).HTTPBind = %q, want 127.0.0.1", c.HTTPBind)
	}
}

// Panel-proxy SSO secret path: default /etc/firerouter/sso.key, overridable by
// config file sso_key_file and (highest priority) FIREROUTER_IOT_SSO_KEY_FILE.
func TestSSOKeyFileDefaultAndOverride(t *testing.T) {
	if d := Default(); d.SSOKeyFile != "/etc/firerouter/sso.key" {
		t.Fatalf("Default().SSOKeyFile = %q, want /etc/firerouter/sso.key", d.SSOKeyFile)
	}
	dir := t.TempDir()
	c, err := Load("")
	if err != nil {
		t.Fatalf("Load(\"\"): %v", err)
	}
	if c.SSOKeyFile != "/etc/firerouter/sso.key" {
		t.Fatalf("Load(\"\").SSOKeyFile = %q, want /etc/firerouter/sso.key", c.SSOKeyFile)
	}
	// Existing board config without sso_key_file -> default kept.
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(`{"http_bind":"127.0.0.1","http_port":8090}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = Load(p)
	if err != nil {
		t.Fatalf("Load(minimal): %v", err)
	}
	if c.SSOKeyFile != "/etc/firerouter/sso.key" {
		t.Fatalf("Load(minimal).SSOKeyFile = %q, want default", c.SSOKeyFile)
	}
	// Explicit empty value in file -> still the default.
	if err := os.WriteFile(p, []byte(`{"sso_key_file":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ = Load(p)
	if c.SSOKeyFile != "/etc/firerouter/sso.key" {
		t.Fatalf("Load(empty sso_key_file).SSOKeyFile = %q, want default", c.SSOKeyFile)
	}
	// Explicit value in file.
	if err := os.WriteFile(p, []byte(`{"sso_key_file":"/tmp/custom-sso.key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _ = Load(p)
	if c.SSOKeyFile != "/tmp/custom-sso.key" {
		t.Fatalf("Load(sso_key_file).SSOKeyFile = %q, want /tmp/custom-sso.key", c.SSOKeyFile)
	}
	// Env wins over the file.
	t.Setenv("FIREROUTER_IOT_SSO_KEY_FILE", "/run/test-sso.key")
	c, err = Load(p)
	if err != nil {
		t.Fatalf("Load(env): %v", err)
	}
	if c.SSOKeyFile != "/run/test-sso.key" {
		t.Fatalf("Load(env).SSOKeyFile = %q, want /run/test-sso.key", c.SSOKeyFile)
	}
}
