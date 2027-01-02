package helper

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOtaSelectStagingDirUsesDataPartitionWhenPresent(t *testing.T) {
	data := t.TempDir()
	fallback := t.TempDir()
	if got := otaSelectStagingDir(data, fallback); got != data {
		t.Fatalf("expected data staging dir %q, got %q", data, got)
	}
}

func TestOtaSelectStagingDirFallsBackWhenMissing(t *testing.T) {
	fallback := t.TempDir()
	missing := filepath.Join(t.TempDir(), "ota")
	if got := otaSelectStagingDir(missing, fallback); got != fallback {
		t.Fatalf("expected fallback dir %q, got %q", fallback, got)
	}
}

func TestOtaStagedFileForKindAt(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		otaKindFull:   "firmware.img.gz",
		otaKindRootfs: "rootfs.img.gz",
		otaKindKernel: "kernel.tar.gz",
		otaKindBoot:   "boot.img.gz",
	}
	for kind, want := range cases {
		if got := otaStagedFileForKindAt(dir, kind); got != filepath.Join(dir, want) {
			t.Errorf("kind %s: got %q, want %q", kind, got, filepath.Join(dir, want))
		}
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("temp dir invalid: %v", err)
	}
}
