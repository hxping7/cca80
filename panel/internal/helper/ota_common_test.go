package helper

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOtaFindEMMCDevice(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// SD card (mmcblk0, type SD), boot partitions and a non-MMC block device
	// must be ignored; the eMMC can be mmcblk1 or mmcblk2 depending on probe order.
	write("mmcblk0/device/type", "SD\n")
	write("mmcblk1/device/type", "MMC\n")
	write("mmcblk1boot0/device/type", "MMC\n")
	write("mmcblk2/device/type", "MMC\n")
	write("sda/device/type", "MMC\n")

	got := otaFindEMMCDevice(root)
	if got == "" {
		t.Fatalf("expected an eMMC device, got empty")
	}
	if got != "mmcblk1" && got != "mmcblk2" {
		t.Fatalf("unexpected eMMC device %q", got)
	}
	if got == "mmcblk0" || got == "sda" {
		t.Fatalf("must ignore SD card and non-mmcblk devices, got %q", got)
	}
}

func TestOtaFindEMMCDeviceSingleMmcblk1(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "mmcblk1", "device")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "type"), []byte("MMC\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := otaFindEMMCDevice(root); got != "mmcblk1" {
		t.Fatalf("got %q, want mmcblk1", got)
	}
}

func TestOtaFindEMMCDeviceNone(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "mmcblk0", "device")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "type"), []byte("SD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := otaFindEMMCDevice(root); got != "" {
		t.Fatalf("got %q, want empty when only SD card exists", got)
	}
}
