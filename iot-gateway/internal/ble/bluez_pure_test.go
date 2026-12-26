package ble

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestVariantHelpers(t *testing.T) {
	if got := variantStr(dbus.MakeVariant("abc")); got != "abc" {
		t.Fatalf("str=%s", got)
	}
	if got := variantInt(dbus.MakeVariant(int16(-58))); got != -58 {
		t.Fatalf("int=%d", got)
	}
	if got := variantStrSlice(dbus.MakeVariant([]string{"180f", "1809"})); len(got) != 2 {
		t.Fatalf("slice=%v", got)
	}
	if got := variantObjectPath(dbus.MakeVariant(dbus.ObjectPath("/org/bluez/hci0"))); got != "/org/bluez/hci0" {
		t.Fatalf("path=%s", got)
	}
}

func TestFindAdapter(t *testing.T) {
	objects := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		"/org/bluez/hci0": {
			"org.bluez.Adapter1": {
				"Address":     dbus.MakeVariant("AA:BB:CC:DD:EE:01"),
				"Powered":     dbus.MakeVariant(true),
				"Discovering": dbus.MakeVariant(false),
			},
		},
	}
	p, props := findAdapter(objects, "hci0")
	if string(p) != "/org/bluez/hci0" {
		t.Fatalf("path=%s", p)
	}
	if variantStr(props["Address"]) == "" {
		t.Fatal("missing adapter props")
	}
}

func TestFindDeviceAndCharacteristic(t *testing.T) {
	devPath := dbus.ObjectPath("/org/bluez/hci0/dev_AA_BB_CC_00_00_01")
	charPath := dbus.ObjectPath("/org/bluez/hci0/dev_AA_BB_CC_00_00_01/service0001/char0002")
	objects := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		devPath: {
			"org.bluez.Device1": {
				"Address": dbus.MakeVariant("AA:BB:CC:00:00:01"),
				"UUIDs":   dbus.MakeVariant([]string{"180f"}),
			},
		},
		charPath: {
			"org.bluez.GattCharacteristic1": {
				"UUID": dbus.MakeVariant("2a19"),
			},
		},
	}

	p, props := findDevice(objects, "AA:BB:CC:00:00:01")
	if p == "" || variantStr(props["Address"]) == "" {
		t.Fatalf("device not found: %s", p)
	}

	cp, _ := findCharacteristic(objects, "AA:BB:CC:00:00:01", "2a19")
	if cp != charPath {
		t.Fatalf("char=%s", cp)
	}

	missing, _ := findCharacteristic(objects, "AA:BB:CC:00:00:01", "2a6e")
	if missing != "" {
		t.Fatalf("expected missing char, got %s", missing)
	}
}

func TestServiceUUIDFor(t *testing.T) {
	svcPath := dbus.ObjectPath("/org/bluez/hci0/dev_AA/service0001")
	objects := map[dbus.ObjectPath]map[string]map[string]dbus.Variant{
		svcPath: {
			"org.bluez.GattService1": {"UUID": dbus.MakeVariant("180f")},
		},
	}
	b := newBlueZBackend(testConfig(), nil)
	if got := b.serviceUUIDFor(objects, svcPath); got != "180f" {
		t.Fatalf("uuid=%s", got)
	}
}

func TestAsGATTCharacteristic(t *testing.T) {
	d := decodeCharacteristic(uuidBatteryLevel, []byte{87})
	gc := asGATTCharacteristic(uuidBatteryLevel, []byte{87}, d)
	if gc.ValueHex != "57" || gc.Known != "battery" {
		t.Fatalf("gc=%+v", gc)
	}
}

func TestFakeStopScanAndClose(t *testing.T) {
	f := newFakeBackend("hci0", nil)
	f.StopScan()
	f.Close()
}

func TestParseStepLineJunk(t *testing.T) {
	if _, ok := parseStepLine("not a step"); ok {
		t.Fatal("junk line should not parse")
	}
	if _, ok := parseStepLine(""); ok {
		t.Fatal("empty line should not parse")
	}
}
