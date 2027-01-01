package helper

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOtaDataUsageAndCopyPreservesUserData(t *testing.T) {
	oldRoot := t.TempDir()
	dataMnt := t.TempDir()
	otaTestWrite(t, oldRoot, "srv/shares/alice/photo.jpg", "JPEG-DATA")
	otaTestWrite(t, oldRoot, "var/lib/cca80-panel/site/files/upload.txt", "SITE-ATTACHMENT")
	otaTestWrite(t, oldRoot, "var/lib/cca80-panel/music/song.mp3", "MP3-BYTES")
	otaTestWrite(t, oldRoot, "var/lib/cca80-panel/backups/panel-backup.tar", "BACKUP-DATA")
	otaTestWrite(t, oldRoot, "var/lib/cca80-panel/proxy/configs/outbounds.json", `{"outbounds":[]}`)
	otaTestWrite(t, oldRoot, "var/lib/cca80-panel/proxy/runtime/active.json", `{"running":true}`)
	// 新命名空间优先于旧命名空间。
	otaTestWrite(t, oldRoot, "var/lib/firerouter/panel/music/new-song.mp3", "NEW-MP3")

	u, err := otaDataUsageAt(oldRoot)
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if u.Files < 6 || u.Bytes <= 0 {
		t.Fatalf("unexpected usage: %+v", u)
	}

	res, err := otaCopyUserData(oldRoot, dataMnt)
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	if res.Files < 6 || res.Bytes <= 0 {
		t.Fatalf("unexpected copy result: %+v", res)
	}
	checks := map[string]string{
		"srv/shares/alice/photo.jpg":                            "JPEG-DATA",
		"var/lib/firerouter/panel/site/files/upload.txt":        "SITE-ATTACHMENT",
		"var/lib/firerouter/panel/music/new-song.mp3":           "NEW-MP3",
		"var/lib/firerouter/panel/backups/panel-backup.tar":     "BACKUP-DATA",
		"var/lib/firerouter/panel/proxy/configs/outbounds.json": `{"outbounds":[]}`,
		"var/lib/firerouter/panel/proxy/runtime/active.json":    `{"running":true}`,
	}
	for rel, want := range checks {
		b, err := os.ReadFile(filepath.Join(dataMnt, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read copied %s: %v", rel, err)
		}
		if string(b) != want {
			t.Fatalf("%s = %q, want %q", rel, string(b), want)
		}
	}
	// 旧路径没有同名新路径时映射到新路径；新路径存在时不被旧路径覆盖。
	if _, err := os.Stat(filepath.Join(dataMnt, "var/lib/cca80-panel")); !os.IsNotExist(err) {
		t.Fatalf("legacy path should not be used as destination: err=%v", err)
	}
}

func TestOtaWriteDataFstabAndLink(t *testing.T) {
	root := t.TempDir()
	dataMnt := t.TempDir()
	otaTestWrite(t, root, "etc/fstab", "# existing root line\n/dev/mmcblk2p1 / ext4 defaults 0 1\n")
	otaTestWrite(t, root, "etc/passwd", "root:x:0:0:root:/root:/bin/bash\nfirerouter:x:998:998::/var/lib/firerouter/panel:/usr/sbin/nologin\n")
	otaTestWrite(t, root, "etc/group", "root:x:0:\nfirerouter:x:998:\n")
	otaTestWrite(t, dataMnt, "srv/shares/doc.txt", "share")
	otaTestWrite(t, dataMnt, "var/lib/firerouter/panel/music/a.mp3", "mp3")

	var res OtaRestoreResult
	if err := otaLinkDataPartition(root, dataMnt, "12345678-1234-1234-1234-123456789abc", &res); err != nil {
		t.Fatalf("link: %v", err)
	}
	if !res.DataPreserved || res.DataMount != otaDataMountPoint {
		t.Fatalf("result not marked data preserved: %+v", res)
	}
	fstab := otaTestRead(t, root, "etc/fstab")
	if !strings.Contains(fstab, "/dev/mmcblk2p1 / ext4 defaults 0 1") {
		t.Fatalf("existing fstab entry lost: %s", fstab)
	}
	if !strings.Contains(fstab, "UUID=12345678-1234-1234-1234-123456789abc /mnt/firerouter-data ext4 defaults,noatime,nofail 0 2") {
		t.Fatalf("data partition entry missing: %s", fstab)
	}
	for _, rel := range []string{"srv/shares", "var/lib/firerouter/panel/site", "var/lib/firerouter/panel/music", "var/lib/firerouter/panel/backups", "var/lib/firerouter/panel/proxy/configs", "var/lib/firerouter/panel/proxy/runtime"} {
		want := "/mnt/firerouter-data/" + rel + " /" + rel + " none bind,nofail"
		if !strings.Contains(fstab, want) {
			t.Fatalf("bind entry missing for %s: %s", rel, fstab)
		}
		if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil || !fi.IsDir() {
			t.Fatalf("mount target %s missing: %v", rel, err)
		}
	}
	// 幂等重写不应产生重复块。
	if err := otaWriteDataFstab(root, "12345678-1234-1234-1234-123456789abc"); err != nil {
		t.Fatal(err)
	}
	fstab2 := otaTestRead(t, root, "etc/fstab")
	if strings.Count(fstab2, otaDataFstabBegin) != 1 || strings.Count(fstab2, otaDataFstabEnd) != 1 {
		t.Fatalf("fstab block duplicated: %s", fstab2)
	}
}

func TestOtaRestoreWithDataPartitionEndToEnd(t *testing.T) {
	oldRoot, newRoot, dataMnt := t.TempDir(), t.TempDir(), t.TempDir()
	otaTestWrite(t, oldRoot, "etc/passwd", "root:x:0:0:root:/root:/bin/bash\ncca80:x:997:982::/var/lib/cca80-panel:/usr/sbin/nologin\n")
	otaTestWrite(t, oldRoot, "etc/group", "root:x:0:\ncca80:x:982:\n")
	otaTestWrite(t, oldRoot, "etc/cca80-panel/network.json", `{"management_cidr":"192.168.10.253/24"}`)
	otaTestWrite(t, oldRoot, "var/lib/cca80-panel/data.json", `{"admin_password_hash":"oldhash"}`)
	otaTestWrite(t, oldRoot, "var/lib/cca80-panel/site/files/upload.txt", "SITE")
	otaTestWrite(t, oldRoot, "var/lib/cca80-panel/music/song.mp3", "MP3")
	otaTestWrite(t, oldRoot, "srv/shares/pub/readme.txt", "SHARE")

	otaTestWrite(t, newRoot, "etc/passwd", "root:x:0:0:root:/root:/bin/bash\nfirerouter:x:998:998::/var/lib/firerouter/panel:/usr/sbin/nologin\n")
	otaTestWrite(t, newRoot, "etc/group", "root:x:0:\nfirerouter:x:998:\n")
	otaTestWrite(t, newRoot, "etc/fstab", "/dev/mmcblk2p1 / ext4 defaults 0 1\n")

	archive := filepath.Join(t.TempDir(), "cfg.tar.gz")
	if _, err := otaSnapshotConfig(oldRoot, archive); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if _, err := otaCopyUserData(oldRoot, dataMnt); err != nil {
		t.Fatalf("copy data: %v", err)
	}
	uuid := "11111111-2222-3333-4444-555555555555"
	res := otaRestoreConfigModeData(newRoot, archive, otaKindFull, dataMnt, uuid)
	if res.Status != "ok" {
		t.Fatalf("restore failed: %+v", res)
	}
	if !res.DataPreserved || res.DataMount != otaDataMountPoint {
		t.Fatalf("restore result missing data flags: %+v", res)
	}
	if got := otaTestRead(t, newRoot, "etc/firerouter/panel/network.json"); !strings.Contains(got, "192.168.10.253") {
		t.Fatalf("legacy config not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "var/lib/firerouter/panel/data.json"); !strings.Contains(got, "oldhash") {
		t.Fatalf("legacy data.json not restored: %q", got)
	}
	if got := otaTestRead(t, newRoot, "var/lib/firerouter/ota/restore-result.json"); !strings.Contains(got, `"data_preserved": true`) {
		t.Fatalf("restore-result.json missing data_preserved: %s", got)
	}
	if fstab := otaTestRead(t, newRoot, "etc/fstab"); !strings.Contains(fstab, "UUID="+uuid+" "+otaDataMountPoint) {
		t.Fatalf("fstab not linked: %s", fstab)
	}
}

func TestOtaMbrAndExt4Helpers(t *testing.T) {
	mbr := make([]byte, 512)
	mbr[510], mbr[511] = 0x55, 0xAA
	if err := otaSetMbrPartition(mbr, 1, 0x83, 8192, 1000); err != nil {
		t.Fatal(err)
	}
	if err := otaSetMbrPartition(mbr, 2, 0x83, 6291456, 2000); err != nil {
		t.Fatal(err)
	}
	parts, err := otaParseMbr(mbr)
	if err != nil {
		t.Fatal(err)
	}
	if parts[0].StartSector != 8192 || parts[0].Sectors != 1000 || parts[0].Type != 0x83 {
		t.Fatalf("p1 parsed wrong: %+v", parts[0])
	}
	if parts[1].StartSector != 6291456 || parts[1].Sectors != 2000 {
		t.Fatalf("p2 parsed wrong: %+v", parts[1])
	}
	if parts[2].Type != 0 || parts[3].Type != 0 {
		t.Fatalf("unused entries should be zero: %+v", parts)
	}

	sb := make([]byte, 1024)
	binary.LittleEndian.PutUint16(sb[56:58], 0xEF53)
	binary.LittleEndian.PutUint32(sb[24:28], 2) // 4096
	copy(sb[104:120], []byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88})
	copy(sb[120:136], []byte(otaDataLabel))
	got := otaParseExt4Super(sb)
	if !got.Valid || got.BlockSize != 4096 || got.UUID != "12345678-9abc-def0-1122-334455667788" || got.Label != otaDataLabel {
		t.Fatalf("unexpected ext4 super parse: %+v", got)
	}
}
