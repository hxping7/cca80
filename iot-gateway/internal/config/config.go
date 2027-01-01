// Package config holds bootstrap configuration loaded from a JSON file and
// environment variables. Runtime-mutable settings live in SQLite (model.Settings).
package config

import (
	"encoding/json"
	"firerouter-iot/internal/boardprofile"
	"firerouter-iot/internal/envcompat"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config is the bootstrap (process-level) configuration.
type Config struct {
	HTTPBind string `json:"http_bind"`
	HTTPPort int    `json:"http_port"`
	DataDir  string `json:"data_dir"`
	DBPath   string `json:"db_path"`
	LogLevel string `json:"log_level"`

	// MQTT bootstrap defaults (overridden by runtime Settings stored in DB).
	MQTTBind string `json:"mqtt_bind"`
	MQTTPort int    `json:"mqtt_port"`

	// BLE adapter bootstrap configuration.
	BLE BLEConfig `json:"ble"`

	// SSOKeyFile is the shared secret (64 hex chars) used by the FireRouter
	// panel reverse proxy (port 80) to sign X-FireRouter-Auth headers for
	// loopback SSO requests. Default /etc/firerouter/sso.key; env
	// FIREROUTER_IOT_SSO_KEY_FILE overrides (tests / dev).
	SSOKeyFile string `json:"sso_key_file,omitempty"`

	// Path to the config file itself (not serialized).
	Path string `json:"-"`
}

type BLEConfig struct {
	Enabled            bool   `json:"enabled"`
	HCI                string `json:"hci"`               // default hci0
	HelperPath         string `json:"helper_path"`       // /usr/local/libexec/firerouter-iot-helper
	SudoPath           string `json:"sudo_path"`         // default "sudo"
	ScanDurationSec    int    `json:"scan_duration_sec"` // default 8
	PeriodicScan       bool   `json:"periodic_scan"`
	ScanIntervalSec    int    `json:"scan_interval_sec"`    // default 60
	OnlineTimeoutSec   int    `json:"online_timeout_sec"`   // default 90
	Fake               bool   `json:"fake"`                 // simulation backend (tests / dev)
	RecoverCooldownSec int    `json:"recover_cooldown_sec"` // default 30
}

// Default returns the default bootstrap configuration.
//
// The HTTP console/API listens on loopback only (127.0.0.1:8090): the public
// entry is the management panel on port 80, which reverse-proxies /iot/* to
// 127.0.0.1:8090. MQTT stays on all interfaces (0.0.0.0:1883) for devices.
// Set http_bind (or FIREROUTER_IOT_HTTP_BIND) to override for local development.
func Default() *Config {
	bleEnabled, bleHCI := boardprofile.BLEDefaults()
	return &Config{
		HTTPBind:   "127.0.0.1",
		HTTPPort:   8090,
		DataDir:    "/var/lib/firerouter/iot",
		LogLevel:   "info",
		MQTTBind:   "0.0.0.0",
		MQTTPort:   1883,
		SSOKeyFile: "/etc/firerouter/sso.key",
		BLE: BLEConfig{
			Enabled:            bleEnabled,
			HCI:                bleHCI,
			HelperPath:         "/usr/local/libexec/firerouter-iot-helper",
			SudoPath:           "sudo",
			ScanDurationSec:    8,
			PeriodicScan:       true,
			ScanIntervalSec:    60,
			OnlineTimeoutSec:   90,
			RecoverCooldownSec: 30,
		},
	}
}

// Load reads config from path (if non-empty and exists), then applies env
// overrides: FIREROUTER_IOT_HTTP_BIND, FIREROUTER_IOT_HTTP_PORT, FIREROUTER_IOT_DATA_DIR,
// FIREROUTER_IOT_DB_PATH, FIREROUTER_IOT_MQTT_BIND, FIREROUTER_IOT_MQTT_PORT,
// FIREROUTER_IOT_BLE_ENABLED, FIREROUTER_IOT_BLE_FAKE, FIREROUTER_IOT_BLE_HELPER,
// FIREROUTER_IOT_BLE_HCI, FIREROUTER_IOT_LOG_LEVEL, FIREROUTER_IOT_SSO_KEY_FILE.
func Load(path string) (*Config, error) {
	c := Default()
	c.Path = path
	if path != "" {
		raw, err := os.ReadFile(path)
		if err == nil {
			if err := json.Unmarshal(raw, c); err != nil {
				return nil, fmt.Errorf("parse config %s: %w", path, err)
			}
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read config %s: %w", path, err)
		}
	}
	applyEnv(c)
	if c.HTTPPort <= 0 || c.HTTPPort > 65535 {
		return nil, fmt.Errorf("invalid http_port %d", c.HTTPPort)
	}
	if c.HTTPBind == "" {
		c.HTTPBind = "127.0.0.1"
	}
	if c.DataDir == "" {
		c.DataDir = "/var/lib/firerouter/iot"
	}
	if c.DBPath == "" {
		c.DBPath = filepath.Join(c.DataDir, "iot.db")
	}
	if c.MQTTBind == "" {
		c.MQTTBind = "0.0.0.0"
	}
	if c.MQTTPort == 0 {
		c.MQTTPort = 1883
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	if c.SSOKeyFile == "" {
		c.SSOKeyFile = "/etc/firerouter/sso.key"
	}
	if c.BLE.HCI == "" {
		c.BLE.HCI = "hci0"
	}
	if c.BLE.HelperPath == "" {
		c.BLE.HelperPath = "/usr/local/libexec/firerouter-iot-helper"
	}
	if c.BLE.SudoPath == "" {
		c.BLE.SudoPath = "sudo"
	}
	if c.BLE.ScanDurationSec <= 0 {
		c.BLE.ScanDurationSec = 8
	}
	if c.BLE.ScanIntervalSec <= 0 {
		c.BLE.ScanIntervalSec = 60
	}
	if c.BLE.OnlineTimeoutSec <= 0 {
		c.BLE.OnlineTimeoutSec = 90
	}
	if c.BLE.RecoverCooldownSec <= 0 {
		c.BLE.RecoverCooldownSec = 30
	}
	return c, nil
}

func applyEnv(c *Config) {
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_HTTP_BIND")); v != "" {
		c.HTTPBind = v
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_HTTP_PORT")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.HTTPPort = n
		}
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_DATA_DIR")); v != "" {
		c.DataDir = v
		c.DBPath = filepath.Join(v, "iot.db")
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_DB_PATH")); v != "" {
		c.DBPath = v
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_MQTT_BIND")); v != "" {
		c.MQTTBind = v
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_MQTT_PORT")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.MQTTPort = n
		}
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_BLE_ENABLED")); v != "" {
		c.BLE.Enabled = v == "1" || strings.EqualFold(v, "true")
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_BLE_FAKE")); v != "" {
		c.BLE.Fake = v == "1" || strings.EqualFold(v, "true")
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_BLE_HELPER")); v != "" {
		c.BLE.HelperPath = v
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_BLE_HCI")); v != "" {
		c.BLE.HCI = v
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_LOG_LEVEL")); v != "" {
		c.LogLevel = v
	}
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_SSO_KEY_FILE")); v != "" {
		c.SSOKeyFile = v
	}
}
