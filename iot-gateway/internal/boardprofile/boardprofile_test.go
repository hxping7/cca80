package boardprofile

import (
	"encoding/base64"
	"testing"
)

func TestBuiltinDefaultsWhenNotInjected(t *testing.T) {
	old := BuildProfileB64
	BuildProfileB64 = ""
	defer func() { BuildProfileB64 = old }()
	p := Builtin()
	if p.ID != "cubieboard4" || !p.Features.Bluetooth || !p.Bluetooth.Enabled || p.Bluetooth.HCI != "auto" {
		t.Fatalf("unexpected default profile: %+v", p)
	}
	en, hci := BLEDefaults()
	if !en || hci != "hci0" {
		t.Fatalf("BLEDefaults = %v,%q want true,hci0", en, hci)
	}
}

func TestBuiltinUsesInjectedProfile(t *testing.T) {
	raw := `{"id":"generic-arm","arch":"arm64","features":{"bluetooth":false},"bluetooth":{"enabled":true,"hci":"hci2"}}`
	old := BuildProfileB64
	BuildProfileB64 = base64.StdEncoding.EncodeToString([]byte(raw))
	defer func() { BuildProfileB64 = old }()
	p := Builtin()
	if p.ID != "generic-arm" || p.Features.Bluetooth {
		t.Fatalf("injected profile not used: %+v", p)
	}
	en, hci := BLEDefaults()
	if en || hci != "hci2" {
		t.Fatalf("BLEDefaults = %v,%q want false,hci2", en, hci)
	}
}

func TestBuiltinFallsBackOnInvalidBase64(t *testing.T) {
	old := BuildProfileB64
	BuildProfileB64 = "not-base64!!"
	defer func() { BuildProfileB64 = old }()
	if p := Builtin(); p.ID != "cubieboard4" {
		t.Fatalf("fallback id = %q, want cubieboard4", p.ID)
	}
}
