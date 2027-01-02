package ota

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveStagingDirPrefersWritableDataDir(t *testing.T) {
	data := t.TempDir()
	fallback := t.TempDir()
	if got := resolveStagingDir(data, fallback); got != data {
		t.Fatalf("expected %q, got %q", data, got)
	}
}

func TestResolveStagingDirFallsBackWhenMissing(t *testing.T) {
	fallback := t.TempDir()
	missing := filepath.Join(t.TempDir(), "ota")
	if got := resolveStagingDir(missing, fallback); got != fallback {
		t.Fatalf("expected %q, got %q", fallback, got)
	}
}

func TestResolveStagingDirFallsBackWhenPathIsFile(t *testing.T) {
	fallback := t.TempDir()
	file := filepath.Join(t.TempDir(), "ota")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := resolveStagingDir(file, fallback); got != fallback {
		t.Fatalf("expected %q, got %q", fallback, got)
	}
}
