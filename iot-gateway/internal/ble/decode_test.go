package ble

import (
	"encoding/binary"
	"testing"
)

func TestDecodeBattery(t *testing.T) {
	d := decodeCharacteristic(uuidBatteryLevel, []byte{87})
	if d.Key != "battery" || d.Value.(int) != 87 || d.Unit != "%" {
		t.Fatalf("unexpected battery decode: %+v", d)
	}
}

func TestDecodeTemperature(t *testing.T) {
	raw := int16(2340) // 23.40 °C
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, uint16(raw))
	d := decodeCharacteristic(uuidTemperature, b)
	if d.Key != "temperature" || d.Value.(float64) != 23.4 {
		t.Fatalf("unexpected temperature: %+v", d)
	}
	if d.Unit != "°C" {
		t.Fatalf("unit=%s", d.Unit)
	}
}

func TestDecodeNegativeTemperature(t *testing.T) {
	raw := int16(-1525) // -15.25 °C
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, uint16(raw))
	d := decodeCharacteristic(uuidTemperature, b)
	if d.Key != "temperature" {
		t.Fatalf("key=%s", d.Key)
	}
	if v, ok := d.Value.(float64); !ok || v != -15.25 {
		t.Fatalf("value=%v", d.Value)
	}
}

func TestDecodeHumidity(t *testing.T) {
	raw := uint16(5120) // 51.20 %
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, raw)
	d := decodeCharacteristic(uuidHumidity, b)
	if d.Key != "humidity" || d.Value.(float64) != 51.2 {
		t.Fatalf("unexpected humidity: %+v", d)
	}
}

func TestDecodePressure(t *testing.T) {
	raw := uint32(10132) // 1013.2 hPa
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, raw)
	d := decodeCharacteristic(uuidPressure, b)
	if d.Key != "pressure" || d.Value.(float64) != 1013.2 {
		t.Fatalf("unexpected pressure: %+v", d)
	}
	if d.Unit != "hPa" {
		t.Fatalf("unit=%s", d.Unit)
	}
}

func TestDecodeMeta(t *testing.T) {
	d := decodeCharacteristic(uuidModelNumber, []byte("TH-01"))
	if !d.IsMeta || d.Known != "model" || d.Text != "TH-01" {
		t.Fatalf("unexpected meta: %+v", d)
	}
}

func TestDecodeUnknownCharacteristic(t *testing.T) {
	d := decodeCharacteristic("0000abcd-0000-1000-8000-00805f9b34fb", []byte{0x10, 0x20})
	if d.Value == nil {
		t.Fatalf("expected numeric best-effort")
	}
	if d.Known != "" {
		t.Fatalf("known should be empty, got %q", d.Known)
	}
}

func TestNormalizeUUID(t *testing.T) {
	if got := normalizeUUID("2a19"); got != uuidBatteryLevel {
		t.Fatalf("16-bit uuid: %s", got)
	}
	if got := normalizeUUID("2A19"); got != uuidBatteryLevel {
		t.Fatalf("16-bit upper: %s", got)
	}
}
