package model

import "testing"

// TestDefaultSettingsBrand pins the built-in site_name default to the product
// brand "firerouterIoT" (exact spelling: lowercase f, capital I, capital T).
func TestDefaultSettingsBrand(t *testing.T) {
	s := DefaultSettings()
	if s.SiteName != "firerouterIoT" {
		t.Errorf("DefaultSettings().SiteName = %q, want firerouterIoT", s.SiteName)
	}
	if s.MQTT.Port != 1883 || !s.MQTT.Enabled || !s.AutoRegister || s.OnlineTimeoutSec != 300 {
		t.Errorf("DefaultSettings() non-brand defaults changed unexpectedly: %+v", s)
	}
	if s.Notify.TimeoutSec != 8 || s.Retention.TelemetryDays != 7 || s.Retention.MaxDBSizeMB != 96 || s.BLE.ScanDurationSec != 8 || s.BLE.ScanIntervalSec != 60 || s.BLE.OnlineTimeoutSec != 90 || !s.BLE.PeriodicScan {
		t.Errorf("DefaultSettings() nested defaults changed unexpectedly: %+v", s)
	}
}
