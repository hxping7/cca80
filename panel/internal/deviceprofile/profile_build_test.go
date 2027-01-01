package deviceprofile

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestBuiltinUsesInjectedProfile(t *testing.T) {
	p := BuiltinCubieboard4()
	p.ID = "generic-arm"
	p.DisplayName = "Generic ARM Board"
	p.Arch = "arm64"
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	old := BuildProfileB64
	BuildProfileB64 = base64.StdEncoding.EncodeToString(raw)
	defer func() { BuildProfileB64 = old }()
	got := Builtin()
	if got.ID != "generic-arm" || got.Arch != "arm64" || got.DisplayName != "Generic ARM Board" {
		t.Fatalf("injected profile not applied: %+v", got)
	}
}

func TestBuiltinFallsBackOnInvalidInjection(t *testing.T) {
	old := BuildProfileB64
	BuildProfileB64 = "!!!not-base64!!!"
	defer func() { BuildProfileB64 = old }()
	got := Builtin()
	if got.ID != "cubieboard4" {
		t.Fatalf("fallback profile id = %q, want cubieboard4", got.ID)
	}
}

func TestPathSupportsLegacyEnv(t *testing.T) {
	t.Setenv(EnvProfilePath, "")
	t.Setenv(LegacyEnvProfilePath, "/tmp/legacy-device.json")
	if got := Path(); got != "/tmp/legacy-device.json" {
		t.Fatalf("Path() = %q, want legacy path", got)
	}
	t.Setenv(EnvProfilePath, "/tmp/new-device.json")
	if got := Path(); got != "/tmp/new-device.json" {
		t.Fatalf("Path() = %q, want new path", got)
	}
}
