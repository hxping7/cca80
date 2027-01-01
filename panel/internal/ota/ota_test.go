package ota

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// buildTestImage 构造最小可识别的 CC-A80 风格磁盘镜像（MBR + p1@8192 + ext4 卷标 armbi_root）。
func buildTestImage(t *testing.T, total int64, mutate func(img []byte, sbOff int, lbaCount uint32)) []byte {
	t.Helper()
	img := make([]byte, total)
	img[510], img[511] = 0x55, 0xAA
	pe := img[446 : 446+16]
	pe[4] = 0x83
	start := uint32(8192)
	count := uint32((total / 512) - 8192)
	binary.LittleEndian.PutUint32(pe[8:12], start)
	binary.LittleEndian.PutUint32(pe[12:16], count)
	sbOff := int(start)*512 + 1024
	sb := img[sbOff : sbOff+256]
	logBlock := uint32(2) // 4096
	binary.LittleEndian.PutUint32(sb[0x04:0x08], count/8)
	binary.LittleEndian.PutUint32(sb[0x18:0x1c], logBlock)
	binary.LittleEndian.PutUint16(sb[0x38:0x3a], 0xEF53)
	copy(sb[0x78:0x88], "armbi_root")
	if mutate != nil {
		mutate(img, sbOff, count)
	}
	return img
}

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func shaHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

const testImageSize = 8 << 20
const testMinBytes = 7 << 20

func writeTemp(t *testing.T, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "firmware.img.gz")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestValidateImageFileOK(t *testing.T) {
	raw := buildTestImage(t, testImageSize, nil)
	gz := gzipBytes(t, raw)
	p := writeTemp(t, gz)
	info, err := ValidateImageFile(p, testMinBytes, MaxImageBytes)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.Size != int64(len(raw)) {
		t.Fatalf("size=%d want %d", info.Size, len(raw))
	}
	if info.SHA256 != shaHex(raw) {
		t.Fatalf("sha=%s want %s", info.SHA256, shaHex(raw))
	}
}

func TestValidateImageFileRejectsBadInputs(t *testing.T) {
	rawOK := buildTestImage(t, testImageSize, nil)
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"not-gzip", []byte("hello world"), "不是有效的 gzip"},
		{"truncated-gzip", gzipBytes(t, rawOK)[:len(gzipBytes(t, rawOK))/2], "解压 gzip"},
		{"too-small", gzipBytes(t, buildTestImage(t, 6<<20, nil)), "过小"},
		{"bad-mbr-sig", gzipBytes(t, buildTestImage(t, testImageSize, func(img []byte, _ int, _ uint32) { img[510] = 0 })), "MBR"},
		{"bad-part-start", gzipBytes(t, buildTestImage(t, testImageSize, func(img []byte, _ int, _ uint32) {
			binary.LittleEndian.PutUint32(img[446+8:446+12], 2048)
		})), "起点扇区"},
		{"bad-part-type", gzipBytes(t, buildTestImage(t, testImageSize, func(img []byte, _ int, _ uint32) { img[446+4] = 0x0c })), "不是 Linux 分区"},
		{"bad-ext4-magic", gzipBytes(t, buildTestImage(t, testImageSize, func(_ []byte, sbOff int, _ uint32) {
			// set magic bytes after construction: mutate receives img
		})), ""},
	}
	// Fix ext4 magic / label cases with byte-level post-processing.
	for i := range cases {
		if cases[i].name == "bad-ext4-magic" {
			raw := buildTestImage(t, testImageSize, nil)
			sbOff := 8192*512 + 1024
			binary.LittleEndian.PutUint16(raw[sbOff+0x38:sbOff+0x3a], 0x0000)
			cases[i].data = gzipBytes(t, raw)
			cases[i].want = "ext4"
		}
	}
	cases = append(cases, struct {
		name string
		data []byte
		want string
	}{"bad-label", gzipBytes(t, buildTestImage(t, testImageSize, func(_ []byte, sbOff int, _ uint32) {
		copy(buildTestImage(t, testImageSize, nil)[sbOff+0x78:sbOff+0x88], "wrong_label")
	})), ""})
	// Build bad-label image explicitly.
	rawLabel := buildTestImage(t, testImageSize, nil)
	sbOff := 8192*512 + 1024
	for i := 0; i < 16; i++ {
		rawLabel[sbOff+0x78+i] = 0
	}
	copy(rawLabel[sbOff+0x78:], "wrong_label")
	cases[len(cases)-1].data = gzipBytes(t, rawLabel)
	cases[len(cases)-1].want = "卷标"

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := writeTemp(t, tc.data)
			_, err := ValidateImageFile(p, testMinBytes, MaxImageBytes)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			var oe *Error
			if !errors.As(err, &oe) {
				t.Fatalf("expected *Error, got %T: %v", err, err)
			}
			if oe.Status != 400 || oe.Code != "invalid_image" {
				t.Fatalf("unexpected error: %+v", oe)
			}
			if !strings.Contains(oe.Message, tc.want) {
				t.Fatalf("message %q does not contain %q", oe.Message, tc.want)
			}
		})
	}
}

func TestStageUploadAndMeta(t *testing.T) {
	raw := buildTestImage(t, testImageSize, nil)
	gz := gzipBytes(t, raw)
	svc := NewWithOptions(nil, t.TempDir(), testMinBytes, MaxImageBytes)
	st, err := svc.StageUpload(context.Background(), bytes.NewReader(gz), `C:\fakepath\FIREROUTER_test.img.gz`, shaHex(gz), int64(len(gz)), MaxUploadBytes)
	if err != nil {
		t.Fatalf("StageUpload: %v", err)
	}
	if st.Filename != "FIREROUTER_test.img.gz" || st.Size != int64(len(gz)) || st.SHA256 != shaHex(gz) {
		t.Fatalf("bad staged metadata: %+v", st)
	}
	if st.ImgSize != int64(len(raw)) || st.ImgSHA256 != shaHex(raw) {
		t.Fatalf("bad image info: %+v", st)
	}
	got := svc.ReadStaged()
	if got == nil || got.SHA256 != st.SHA256 || got.ImgSHA256 != st.ImgSHA256 {
		t.Fatalf("ReadStaged mismatch: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(svc.Dir(), StagedFileName)); err != nil {
		t.Fatalf("staged file missing: %v", err)
	}
	// 无 helper 时 Arm 在摘要校验后返回 ErrUnavailable；摘要不匹配则是领域错误。
	err = svc.Arm(context.Background(), strings.Repeat("0", 64), "")
	var oe *Error
	if !errors.As(err, &oe) || oe.Code != "sha256_mismatch" {
		t.Fatalf("expected sha256_mismatch, got %v", err)
	}
	// 删除后再次上传：错误 sha、非法 gzip 都不应覆盖已有合法暂存文件。
	before, _ := os.ReadFile(filepath.Join(svc.Dir(), StagedFileName))
	if _, err := svc.StageUpload(context.Background(), bytes.NewReader(gz), "x.img.gz", strings.Repeat("a", 64), int64(len(gz)), MaxUploadBytes); err == nil {
		t.Fatal("expected sha mismatch error")
	} else if errors.As(err, &oe); oe.Code != "sha256_mismatch" {
		t.Fatalf("expected sha256_mismatch, got %v", err)
	}
	if _, err := svc.StageUpload(context.Background(), strings.NewReader("bad"), "x.img.gz", "", 3, MaxUploadBytes); err == nil {
		t.Fatal("expected invalid image error")
	} else if errors.As(err, &oe); oe.Code != "invalid_image" {
		t.Fatalf("expected invalid_image, got %v", err)
	}
	after, _ := os.ReadFile(filepath.Join(svc.Dir(), StagedFileName))
	if !bytes.Equal(before, after) {
		t.Fatal("failed upload corrupted existing staged firmware")
	}
	if err := svc.RemoveStaged(context.Background()); err != nil {
		t.Fatalf("RemoveStaged: %v", err)
	}
	if svc.ReadStaged() != nil {
		t.Fatal("staged firmware still readable after delete")
	}
}

func TestStageUploadTooLarge(t *testing.T) {
	svc := NewWithOptions(nil, t.TempDir(), testMinBytes, MaxImageBytes)
	_, err := svc.StageUpload(context.Background(), strings.NewReader("abc"), "x.img.gz", "", 100, 10)
	var oe *Error
	if !errors.As(err, &oe) || oe.Code != "too_large" || oe.Status != 413 {
		t.Fatalf("expected too_large, got %v", err)
	}
	_, err = svc.StageUpload(context.Background(), strings.NewReader(strings.Repeat("a", 100)), "x.img.gz", "", 0, 10)
	if !errors.As(err, &oe) || oe.Code != "too_large" {
		t.Fatalf("expected streamed too_large, got %v", err)
	}
}

const testKernelRelease = "6.12.123-legacy-sunxi"

type testTarEntry struct {
	name string
	typ  byte
	data []byte
	link string
}

func buildTestKernelTarGz(t *testing.T, release string, mutate func([]testTarEntry) []testTarEntry) []byte {
	t.Helper()
	mf, _ := json.Marshal(KernelManifest{Format: KernelManifestVersion, Kind: KindKernel, Board: KernelBoardName, KernelRelease: release})
	entries := []testTarEntry{
		{name: "manifest.json", typ: tar.TypeReg, data: mf},
		{name: "boot/", typ: tar.TypeDir},
		{name: "boot/vmlinuz-" + release, typ: tar.TypeReg, data: []byte("KERNEL")},
		{name: "boot/uInitrd-" + release, typ: tar.TypeReg, data: []byte("UINITRD")},
		{name: "boot/initrd.img-" + release, typ: tar.TypeReg, data: []byte("INITRD")},
		{name: "boot/dtb-" + release + "/", typ: tar.TypeDir},
		{name: "boot/dtb-" + release + "/" + KernelBoardDTB, typ: tar.TypeReg, data: []byte("DTB")},
		{name: "boot/System.map-" + release, typ: tar.TypeReg, data: []byte("SYSMAP")},
		{name: "boot/config-" + release, typ: tar.TypeReg, data: []byte("CONFIG")},
		{name: "boot/zImage", typ: tar.TypeSymlink, link: "vmlinuz-" + release},
		{name: "boot/uInitrd", typ: tar.TypeSymlink, link: "uInitrd-" + release},
		{name: "boot/dtb", typ: tar.TypeSymlink, link: "dtb-" + release},
		{name: "lib/modules/" + release + "/", typ: tar.TypeDir},
		{name: "lib/modules/" + release + "/modules.dep", typ: tar.TypeReg, data: []byte("kernel/foo.ko:")},
		{name: "lib/modules/" + release + "/kernel/foo.ko", typ: tar.TypeReg, data: []byte("KO")},
	}
	if mutate != nil {
		entries = mutate(entries)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o644, Typeflag: e.typ, Linkname: e.link}
		if e.typ == tar.TypeDir {
			hdr.Mode = 0o755
		}
		if e.typ == tar.TypeReg {
			hdr.Size = int64(len(e.data))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write(e.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildTestRootfsImage(size int64) []byte {
	raw := make([]byte, size)
	sb := raw[1024 : 1024+256]
	logBlock := uint32(2)
	bs := int64(1024) << logBlock
	binary.LittleEndian.PutUint32(sb[0x04:0x08], uint32(size/bs))
	binary.LittleEndian.PutUint32(sb[0x18:0x1c], logBlock)
	binary.LittleEndian.PutUint16(sb[0x38:0x3a], 0xEF53)
	copy(sb[0x78:0x88], "armbi_root")
	return raw
}

func buildTestBootPayload() []byte {
	p := make([]byte, BootPayloadBytes)
	copy(p[4:12], "eGON.BT0")
	return p
}

func TestDetectKind(t *testing.T) {
	cases := map[string]string{
		"CCA80.img.gz":                  KindFull,
		"CCA80.rootfs.img.gz":           KindRootfs,
		"CCA80.kernel.tar.gz":           KindKernel,
		"CCA80.boot.img.gz":             KindBoot,
		"C:\\fakepath\\x.rootfs.img.gz": KindRootfs,
		"firmware.tar":                  "",
		"":                              "",
	}
	for name, want := range cases {
		if got := DetectKind(name); got != want {
			t.Fatalf("DetectKind(%q)=%q want %q", name, got, want)
		}
	}
}

func TestValidateRootfsBootAndKernel(t *testing.T) {
	dir := t.TempDir()
	// rootfs
	rootfsRaw := buildTestRootfsImage(testImageSize)
	rootfsPath := filepath.Join(dir, "rootfs.gz")
	if err := os.WriteFile(rootfsPath, gzipBytes(t, rootfsRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	ri, err := ValidateRootfsImageFile(rootfsPath, testMinBytes, MaxImageBytes)
	if err != nil {
		t.Fatalf("ValidateRootfsImageFile: %v", err)
	}
	if ri.Size != int64(len(rootfsRaw)) || ri.SHA256 != shaHex(rootfsRaw) {
		t.Fatalf("bad rootfs info: %+v", ri)
	}
	// wrong label rejected
	badRoot := buildTestRootfsImage(testImageSize)
	copy(badRoot[1024+0x78:1024+0x88], "wrong_label\000\000\000\000\000")
	badPath := filepath.Join(dir, "bad-rootfs.gz")
	_ = os.WriteFile(badPath, gzipBytes(t, badRoot), 0o600)
	if _, err := ValidateRootfsImageFile(badPath, testMinBytes, MaxImageBytes); err == nil || !strings.Contains(err.Error(), "卷标") {
		t.Fatalf("expected label error, got %v", err)
	}

	// boot payload
	bootRaw := buildTestBootPayload()
	bootPath := filepath.Join(dir, "boot.gz")
	if err := os.WriteFile(bootPath, gzipBytes(t, bootRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	bi, err := ValidateBootImage(bootPath)
	if err != nil {
		t.Fatalf("ValidateBootImage: %v", err)
	}
	if bi.Size != BootPayloadBytes || bi.SHA256 != shaHex(bootRaw) {
		t.Fatalf("bad boot info: %+v", bi)
	}
	badBoot := buildTestBootPayload()
	copy(badBoot[4:12], "XXXXXXXX")
	badBootPath := filepath.Join(dir, "bad-boot.gz")
	_ = os.WriteFile(badBootPath, gzipBytes(t, badBoot), 0o600)
	if _, err := ValidateBootImage(badBootPath); err == nil || !strings.Contains(err.Error(), "eGON") {
		t.Fatalf("expected eGON error, got %v", err)
	}

	// kernel bundle
	kb := buildTestKernelTarGz(t, testKernelRelease, nil)
	kernelPath := filepath.Join(dir, "kernel.tar.gz")
	if err := os.WriteFile(kernelPath, kb, 0o600); err != nil {
		t.Fatal(err)
	}
	ki, err := ValidateKernelBundle(kernelPath)
	if err != nil {
		t.Fatalf("ValidateKernelBundle: %v", err)
	}
	if ki.Kind != KindKernel || ki.KernelRelease != testKernelRelease || ki.Size <= 0 || ki.SHA256 == "" {
		t.Fatalf("bad kernel info: %+v", ki)
	}
}

func TestValidateKernelBundleRejectsBadArchives(t *testing.T) {
	cases := []struct {
		name   string
		mutate func([]testTarEntry) []testTarEntry
		want   string
	}{
		{"manifest-not-first", func(e []testTarEntry) []testTarEntry { return append([]testTarEntry{e[2]}, e[:2]...) }, "第一个条目"},
		{"wrong-kind", func(e []testTarEntry) []testTarEntry {
			mf, _ := json.Marshal(KernelManifest{Format: 1, Kind: "full", KernelRelease: testKernelRelease})
			e[0].data = mf
			return e
		}, "不受支持"},
		{"bad-release", func(e []testTarEntry) []testTarEntry {
			mf, _ := json.Marshal(KernelManifest{Format: 1, Kind: KindKernel, KernelRelease: "../bad"})
			e[0].data = mf
			return e
		}, "kernel_release"},
		{"traversal", func(e []testTarEntry) []testTarEntry {
			return append(e, testTarEntry{name: "lib/modules/" + testKernelRelease + "/../../../../evil", typ: tar.TypeReg, data: []byte("x")})
		}, "非法路径"},
		{"extra-path", func(e []testTarEntry) []testTarEntry {
			return append(e, testTarEntry{name: "etc/passwd", typ: tar.TypeReg, data: []byte("x")})
		}, "不允许的路径"},
		{"bad-symlink", func(e []testTarEntry) []testTarEntry {
			e[9].link = "../../etc/passwd"
			return e
		}, "符号链接"},
		{"missing-vmlinuz", func(e []testTarEntry) []testTarEntry {
			out := make([]testTarEntry, 0, len(e))
			for _, x := range e {
				if !strings.HasPrefix(x.name, "boot/vmlinuz-") {
					out = append(out, x)
				}
			}
			return out
		}, "缺少必需文件"},
		{"symlink-not-regular", func(e []testTarEntry) []testTarEntry {
			for i := range e {
				if e[i].name == "boot/zImage" {
					e[i].typ = tar.TypeReg
					e[i].link = ""
					e[i].data = []byte("not-a-link")
				}
			}
			return e
		}, "缺少符号链接"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kb := buildTestKernelTarGz(t, testKernelRelease, tc.mutate)
			p := filepath.Join(t.TempDir(), "bad.kernel.tar.gz")
			if err := os.WriteFile(p, kb, 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := ValidateKernelBundle(p)
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestStageUploadSwitchesKinds(t *testing.T) {
	svc := NewWithOptions(nil, t.TempDir(), testMinBytes, MaxImageBytes)
	ctx := context.Background()
	rootfsGz := gzipBytes(t, buildTestRootfsImage(testImageSize))
	st, err := svc.StageUpload(ctx, bytes.NewReader(rootfsGz), "CCA80.rootfs.img.gz", "", int64(len(rootfsGz)), MaxUploadBytes)
	if err != nil {
		t.Fatalf("stage rootfs: %v", err)
	}
	if st.Kind != KindRootfs || st.ImgSize != testImageSize {
		t.Fatalf("bad rootfs staged: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(svc.Dir(), StagedFileRootfs)); err != nil {
		t.Fatalf("rootfs staged file missing: %v", err)
	}

	kb := buildTestKernelTarGz(t, testKernelRelease, nil)
	st, err = svc.StageUpload(ctx, bytes.NewReader(kb), "CCA80.kernel.tar.gz", shaHex(kb), int64(len(kb)), MaxUploadBytes)
	if err != nil {
		t.Fatalf("stage kernel: %v", err)
	}
	if st.Kind != KindKernel || st.KernelRelease != testKernelRelease {
		t.Fatalf("bad kernel staged: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(svc.Dir(), StagedFileKernel)); err != nil {
		t.Fatalf("kernel staged file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(svc.Dir(), StagedFileRootfs)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old rootfs staged file should be removed, got %v", err)
	}

	bootGz := gzipBytes(t, buildTestBootPayload())
	st, err = svc.StageUpload(ctx, bytes.NewReader(bootGz), "CCA80.boot.img.gz", "", int64(len(bootGz)), MaxUploadBytes)
	if err != nil {
		t.Fatalf("stage boot: %v", err)
	}
	if st.Kind != KindBoot || st.ImgSize != BootPayloadBytes {
		t.Fatalf("bad boot staged: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(svc.Dir(), StagedFileBoot)); err != nil {
		t.Fatalf("boot staged file missing: %v", err)
	}
	if got := svc.ReadStaged(); got == nil || got.Kind != KindBoot {
		t.Fatalf("ReadStaged after boot = %+v", got)
	}
	if _, err := svc.StageUpload(ctx, strings.NewReader("abc"), "unknown.bin", "", 3, MaxUploadBytes); err == nil {
		t.Fatal("unknown extension accepted")
	} else if oe, ok := err.(*Error); !ok || oe.Code != "invalid_filename" {
		t.Fatalf("expected invalid_filename, got %v", err)
	}
	if err := svc.RemoveStaged(ctx); err != nil {
		t.Fatalf("RemoveStaged: %v", err)
	}
	for _, name := range []string{StagedFileFull, StagedFileRootfs, StagedFileKernel, StagedFileBoot} {
		if _, err := os.Stat(filepath.Join(svc.Dir(), name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("staged file %s not removed: %v", name, err)
		}
	}
}

func TestValidateImageFileWithProgress(t *testing.T) {
	raw := buildTestImage(t, testImageSize, nil)
	gz := gzipBytes(t, raw)
	p := writeTemp(t, gz)
	var reports []int64
	var lastTotal int64
	info, err := ValidateImageFileWithProgress(p, testMinBytes, MaxImageBytes, func(done, total int64) {
		reports = append(reports, done)
		lastTotal = total
	})
	if err != nil {
		t.Fatalf("ValidateImageFileWithProgress: %v", err)
	}
	if info.Size != int64(len(raw)) {
		t.Fatalf("size=%d want %d", info.Size, len(raw))
	}
	if len(reports) == 0 {
		t.Fatal("expected at least one progress callback")
	}
	var prev int64 = -1
	for _, n := range reports {
		if n < prev {
			t.Fatalf("progress went backwards: %v", reports)
		}
		prev = n
	}
	if lastTotal != int64(len(gz)) {
		t.Fatalf("progress total=%d want %d", lastTotal, len(gz))
	}
	if reports[len(reports)-1] <= 0 || reports[len(reports)-1] > int64(len(gz)) {
		t.Fatalf("last progress=%d out of range (compressed size=%d)", reports[len(reports)-1], len(gz))
	}
}

func TestStageUploadProgressStates(t *testing.T) {
	svc := NewWithOptions(nil, t.TempDir(), testMinBytes, MaxImageBytes)
	if p := svc.Progress(); p.Phase != "idle" || p.Active {
		t.Fatalf("initial progress = %+v", p)
	}
	ctx := context.Background()
	raw := buildTestImage(t, testImageSize, nil)
	gz := gzipBytes(t, raw)
	if _, err := svc.StageUpload(ctx, bytes.NewReader(gz), "progress-test.img.gz", shaHex(gz), int64(len(gz)), MaxUploadBytes); err != nil {
		t.Fatalf("StageUpload: %v", err)
	}
	p := svc.Progress()
	if p.Phase != "done" || p.Active || p.Percent != 100 || p.Bytes != int64(len(gz)) || p.Total != int64(len(gz)) ||
		p.Kind != KindFull || p.Filename != "progress-test.img.gz" || p.Error != "" {
		t.Fatalf("done progress = %+v", p)
	}
	// 损坏包：进度应转入 error 并记录失败原因，同时不破坏已暂存文件。
	bad := gzipBytes(t, raw)[:20]
	if _, err := svc.StageUpload(ctx, bytes.NewReader(bad), "bad-progress.img.gz", "", int64(len(bad)), MaxUploadBytes); err == nil {
		t.Fatal("expected error for truncated gzip")
	}
	p = svc.Progress()
	if p.Phase != "error" || p.Active || p.Error == "" {
		t.Fatalf("error progress = %+v", p)
	}
	if got := svc.ReadStaged(); got == nil || got.SHA256 != shaHex(gz) {
		t.Fatalf("existing staged firmware should remain intact, got %+v", got)
	}
}
