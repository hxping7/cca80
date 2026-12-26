package ble

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
)

// Known BLE GATT characteristic UUIDs (128-bit, BlueZ canonical form).
const (
	uuidBatteryLevel = "00002a19-0000-1000-8000-00805f9b34fb"
	uuidTemperature  = "00002a6e-0000-1000-8000-00805f9b34fb"
	uuidHumidity     = "00002a6f-0000-1000-8000-00805f9b34fb"
	uuidPressure     = "00002a6d-0000-1000-8000-00805f9b34fb"
	uuidManufacturer = "00002a29-0000-1000-8000-00805f9b34fb"
	uuidModelNumber  = "00002a24-0000-1000-8000-00805f9b34fb"
	uuidFirmwareRev  = "00002a26-0000-1000-8000-00805f9b34fb"
	uuidSerialNumber = "00002a25-0000-1000-8000-00805f9b34fb"
)

// knownMeta maps a meta characteristic UUID to the meta map key.
var knownMeta = map[string]string{
	uuidManufacturer: "manufacturer",
	uuidModelNumber:  "model",
	uuidFirmwareRev:  "firmware",
	uuidSerialNumber: "serial",
}

// normalizeUUID returns the lower-case canonical UUID. Accepts 16-bit
// (e.g. "2a19"), 32-bit and 128-bit forms.
func normalizeUUID(u string) string {
	u = strings.TrimSpace(strings.ToLower(u))
	switch len(u) {
	case 4: // 16-bit
		return "0000" + u + "-0000-1000-8000-00805f9b34fb"
	case 8: // 32-bit
		return u + "-0000-1000-8000-00805f9b34fb"
	}
	return u
}

// isPrintable reports whether b is a reasonable printable ASCII/UTF-8 string.
func printableText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	for _, c := range b {
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' {
			return ""
		}
	}
	return strings.TrimRight(string(b), "\x00")
}

// decodedChar is the result of decoding one characteristic value.
type decodedChar struct {
	Key    string // telemetry key (empty for meta/unknown)
	Unit   string // unit for telemetry readings
	Value  any    // numeric reading value (nil for meta/unknown)
	Text   string // decoded text for meta/unknown
	Known  string // known tag: "battery", "temperature", ...
	IsMeta bool
}

// decodeCharacteristic decodes a GATT characteristic value according to the
// Bluetooth SIG / BlueZ conventions. Unknown characteristics still report
// hex and a best-effort numeric/text interpretation.
//
// Pressure (0x2A6D) per Bluetooth Health Device Profile: uint16/uint32
// little-endian scaled by 0.1 kPa; kPa*10 == hPa (hectopascal), so the
// reported unit is hPa and value = raw/10.
func decodeCharacteristic(uuid string, data []byte) decodedChar {
	nu := normalizeUUID(uuid)

	switch nu {
	case uuidBatteryLevel:
		if len(data) >= 1 {
			v := int(data[0])
			return decodedChar{Key: "battery", Unit: "%", Value: v, Known: "battery", Text: fmt.Sprintf("%d %%", v)}
		}
	case uuidTemperature:
		if len(data) >= 2 {
			raw := int16(binary.LittleEndian.Uint16(data[:2]))
			v := float64(raw) / 100.0
			return decodedChar{Key: "temperature", Unit: "°C", Value: v, Known: "temperature", Text: fmt.Sprintf("%.2f °C", v)}
		}
	case uuidHumidity:
		if len(data) >= 2 {
			raw := uint16(binary.LittleEndian.Uint16(data[:2]))
			v := float64(raw) / 100.0
			return decodedChar{Key: "humidity", Unit: "%", Value: v, Known: "humidity", Text: fmt.Sprintf("%.2f %%", v)}
		}
	case uuidPressure:
		if len(data) >= 2 {
			var raw uint64
			if len(data) >= 4 {
				raw = uint64(binary.LittleEndian.Uint32(data[:4]))
			} else {
				raw = uint64(binary.LittleEndian.Uint16(data[:2]))
			}
			v := float64(raw) / 10.0 // 0.1 kPa -> hPa
			return decodedChar{Key: "pressure", Unit: "hPa", Value: v, Known: "pressure", Text: fmt.Sprintf("%.1f hPa", v)}
		}
	case uuidManufacturer, uuidModelNumber, uuidFirmwareRev, uuidSerialNumber:
		return decodedChar{Known: knownMeta[nu], IsMeta: true, Text: printableText(data)}
	}

	// Unknown: best-effort numeric + text.
	var num any
	switch len(data) {
	case 1:
		num = int(data[0])
	case 2:
		num = binary.LittleEndian.Uint16(data)
	case 4:
		num = binary.LittleEndian.Uint32(data)
	}
	return decodedChar{
		Value: num,
		Text:  printableText(data),
		Known: "",
	}
}

// asGATTCharacteristic builds the public GATTCharacteristic for a decoded value.
func asGATTCharacteristic(uuid string, data []byte, d decodedChar) GATTCharacteristic {
	hexVal := strings.ToUpper(hex.EncodeToString(data))
	return GATTCharacteristic{
		UUID:      normalizeUUID(uuid),
		ValueHex:  hexVal,
		ValueNum:  d.Value,
		ValueText: d.Text,
		Known:     d.Known,
	}
}
