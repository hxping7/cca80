package ota

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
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
	st, err := svc.StageUpload(context.Background(), bytes.NewReader(gz), `C:\fakepath\CCA80_test.img.gz`, shaHex(gz), int64(len(gz)), MaxUploadBytes)
	if err != nil {
		t.Fatalf("StageUpload: %v", err)
	}
	if st.Filename != "CCA80_test.img.gz" || st.Size != int64(len(gz)) || st.SHA256 != shaHex(gz) {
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
