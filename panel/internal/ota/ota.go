// Package ota 实现 Web 上传固件升级（OTA）的后端服务层：
// 暂存 .img.gz、校验 MBR/ext4 布局与 sha256、调用 root helper 写入升级标记。
package ota

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cca80-panel/internal/helperclient"
)

const (
	// DefaultDir 是板端暂存目录（与 root helper / initramfs 脚本约定一致）。
	DefaultDir = "/var/lib/cca80-ota"
	// StagedFileName 是暂存固件文件名。
	StagedFileName = "firmware.img.gz"
	// MetaFileName 是暂存固件元数据文件名。
	MetaFileName = "meta.json"

	// MaxUploadBytes 是单个压缩固件包的大小上限（1.5 GiB）。
	MaxUploadBytes int64 = 1536 << 20
	// MinImageBytes 是解压后镜像的最小尺寸（1 GiB），防止误传小文件。
	MinImageBytes int64 = 1 << 30
	// MaxImageBytes 是解压后镜像的最大尺寸（4 GiB）。
	MaxImageBytes int64 = 4 << 30
	// FreeSpaceReserve 上传前为文件系统预留的安全余量。
	FreeSpaceReserve int64 = 128 << 20

	partStartSector = 8192
	headReadBytes   = 6 << 20 // 覆盖 MBR + p1 起点后的 ext4 超级块（约 4.2MB）
)

// Error 是 OTA 领域错误，带 HTTP 状态码。
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func otaErr(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}

// Staged 描述已上传并通过校验、等待写入的固件包。
type Staged struct {
	Filename   string `json:"filename"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	ImgSize    int64  `json:"img_size"`
	ImgSHA256  string `json:"img_sha256"`
	UploadedAt string `json:"uploaded_at"`
}

// RestoreResult 是上次 OTA 升级后配置恢复的结果（helper ota-status.last_restore）。
type RestoreResult struct {
	Status         string   `json:"status"`
	Time           string   `json:"time"`
	RestoredFiles  int      `json:"restored_files"`
	AccountsMerged bool     `json:"accounts_merged"`
	Warnings       []string `json:"warnings,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// HelperStatus 是 helper ota-status 的返回。
type HelperStatus struct {
	Supported    bool           `json:"supported"`
	PendingArmed bool           `json:"pending_armed"`
	FreeBytes    int64          `json:"free_bytes"`
	DiskBytes    int64          `json:"disk_bytes"`
	LastRestore  *RestoreResult `json:"last_restore,omitempty"`
}

// Status 是 GET /api/ota/status 的完整状态。
type Status struct {
	HelperAvailable bool           `json:"helper_available"`
	Supported       bool           `json:"supported"`
	PendingArmed    bool           `json:"pending_armed"`
	FreeBytes       int64          `json:"free_bytes"`
	DiskBytes       int64          `json:"disk_bytes"`
	LastRestore     *RestoreResult `json:"last_restore,omitempty"`
	Staged          *Staged        `json:"staged"`
	MaxUploadBytes  int64          `json:"max_upload_bytes"`
	MinImageBytes   int64          `json:"min_image_bytes"`
	MaxImageBytes   int64          `json:"max_image_bytes"`
}

// ImageInfo 是解压后镜像的校验结果。
type ImageInfo struct {
	Size   int64
	SHA256 string
}

// Service OTA 服务。
type Service struct {
	hc            *helperclient.Client
	dir           string
	minImageBytes int64
	maxImageBytes int64
	mu            sync.Mutex
}

// New 使用默认/环境变量配置构造服务。
func New(hc *helperclient.Client) *Service {
	dir := strings.TrimSpace(os.Getenv("CCA80_OTA_DIR"))
	if dir == "" {
		dir = DefaultDir
	}
	minBytes := MinImageBytes
	if raw := strings.TrimSpace(os.Getenv("CCA80_OTA_MIN_IMAGE_BYTES")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v >= 1<<20 && v <= MaxImageBytes {
			minBytes = v
		}
	}
	return NewWithOptions(hc, dir, minBytes, MaxImageBytes)
}

// NewWithOptions 允许测试指定目录与镜像尺寸上下限。
func NewWithOptions(hc *helperclient.Client, dir string, minBytes, maxBytes int64) *Service {
	return &Service{hc: hc, dir: dir, minImageBytes: minBytes, maxImageBytes: maxBytes}
}

// Dir 返回暂存目录。
func (s *Service) Dir() string { return s.dir }

func (s *Service) stagedPath() string { return filepath.Join(s.dir, StagedFileName) }
func (s *Service) metaPath() string   { return filepath.Join(s.dir, MetaFileName) }

func normalizeSHA(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

func validSHA(v string) bool {
	if len(v) != 64 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Status 汇总 helper 状态与本地上传元数据。
func (s *Service) Status(ctx context.Context) (Status, error) {
	st := Status{
		MaxUploadBytes: MaxUploadBytes,
		MinImageBytes:  s.minImageBytes,
		MaxImageBytes:  s.maxImageBytes,
	}
	if s.hc != nil && s.hc.Available() {
		hs, err := s.callHelperStatus(ctx)
		if err != nil {
			return st, err
		}
		st.HelperAvailable = true
		st.Supported = hs.Supported
		st.PendingArmed = hs.PendingArmed
		st.FreeBytes = hs.FreeBytes
		st.DiskBytes = hs.DiskBytes
		st.LastRestore = hs.LastRestore
	}
	st.Staged = s.ReadStaged()
	return st, nil
}

func (s *Service) callHelperStatus(ctx context.Context) (HelperStatus, error) {
	var hs HelperStatus
	if s.hc == nil || !s.hc.Available() {
		return hs, helperclient.ErrUnavailable
	}
	if err := s.hc.Call(ctx, &hs, "ota-status"); err != nil {
		return hs, err
	}
	return hs, nil
}

// ReadStaged 读取已暂存固件元数据；不存在或损坏返回 nil。
func (s *Service) ReadStaged() *Staged {
	raw, err := os.ReadFile(s.metaPath())
	if err != nil {
		return nil
	}
	var st Staged
	if json.Unmarshal(raw, &st) != nil || st.SHA256 == "" || st.Size <= 0 || st.ImgSHA256 == "" || st.ImgSize <= 0 {
		return nil
	}
	fi, err := os.Stat(s.stagedPath())
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != st.Size {
		return nil
	}
	return &st
}

func (s *Service) writeMeta(st Staged) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".meta-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o640); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.metaPath()); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// StageUpload 流式保存并校验上传的 .img.gz。
// 返回的 *Staged 已落盘为固件暂存文件与 meta.json。
func (s *Service) StageUpload(ctx context.Context, src io.Reader, filename, expectedSHA string, contentLength, maxBytes int64) (*Staged, error) {
	if maxBytes <= 0 {
		maxBytes = MaxUploadBytes
	}
	expectedSHA = normalizeSHA(expectedSHA)
	if expectedSHA != "" && !validSHA(expectedSHA) {
		return nil, otaErr(http.StatusBadRequest, "invalid_argument", "期望的 sha256 需为 64 位十六进制字符串")
	}
	if contentLength > maxBytes {
		return nil, otaErr(http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("固件包超过大小上限（%d MB）", maxBytes>>20))
	}
	if !s.mu.TryLock() {
		return nil, otaErr(http.StatusConflict, "busy", "已有上传或固件操作正在进行，请稍后再试")
	}
	defer s.mu.Unlock()

	if s.hc != nil && s.hc.Available() {
		hs, err := s.callHelperStatus(ctx)
		if err != nil {
			return nil, err
		}
		if !hs.Supported {
			return nil, otaErr(http.StatusConflict, "ota_not_supported", "当前系统未启用 OTA（缺少 initramfs 写入支持），请先烧录支持 OTA 的镜像")
		}
		need := contentLength
		if need <= 0 {
			need = 768 << 20 // 未知长度时按典型压缩镜像大小保守估算
		}
		if hs.FreeBytes > 0 && hs.FreeBytes < need+FreeSpaceReserve {
			return nil, otaErr(http.StatusInsufficientStorage, "insufficient_space",
				fmt.Sprintf("eMMC 剩余空间不足：可用 %d MB，需要约 %d MB", hs.FreeBytes>>20, (need+FreeSpaceReserve)>>20))
		}
	}

	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return nil, otaErr(http.StatusInternalServerError, "storage_error", "无法访问 OTA 暂存目录："+err.Error())
	}
	tmp, err := os.CreateTemp(s.dir, ".upload-*.part")
	if err != nil {
		return nil, otaErr(http.StatusInternalServerError, "storage_error", "无法创建临时文件："+err.Error())
	}
	tmpName := tmp.Name()
	keepTmp := false
	defer func() {
		if !keepTmp {
			_ = os.Remove(tmpName)
		}
	}()
	_ = tmp.Chmod(0o640)

	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(src, maxBytes+1))
	if copyErr != nil {
		_ = tmp.Close()
		var mbe *http.MaxBytesError
		if errors.As(copyErr, &mbe) {
			return nil, otaErr(http.StatusRequestEntityTooLarge, "too_large",
				fmt.Sprintf("固件包超过大小上限（%d MB）", maxBytes>>20))
		}
		return nil, otaErr(http.StatusBadRequest, "upload_failed", "读取上传内容失败（连接可能已中断）："+copyErr.Error())
	}
	if n > maxBytes {
		_ = tmp.Close()
		return nil, otaErr(http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("固件包超过大小上限（%d MB）", maxBytes>>20))
	}
	if n == 0 {
		_ = tmp.Close()
		return nil, otaErr(http.StatusBadRequest, "empty_file", "上传的固件文件为空")
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, otaErr(http.StatusInternalServerError, "storage_error", "写入暂存文件失败："+err.Error())
	}
	if err := tmp.Close(); err != nil {
		return nil, otaErr(http.StatusInternalServerError, "storage_error", "保存暂存文件失败："+err.Error())
	}

	gzSHA := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA != "" && gzSHA != expectedSHA {
		return nil, otaErr(http.StatusBadRequest, "sha256_mismatch",
			fmt.Sprintf("上传文件 sha256 与期望不一致（实际 %s，期望 %s）", gzSHA, expectedSHA))
	}

	info, err := ValidateImageFile(tmpName, s.minImageBytes, s.maxImageBytes)
	if err != nil {
		var oe *Error
		if errors.As(err, &oe) {
			return nil, oe
		}
		return nil, otaErr(http.StatusBadRequest, "invalid_image", "固件校验失败："+err.Error())
	}

	var diskBytes int64
	if s.hc != nil && s.hc.Available() {
		if hs, herr := s.callHelperStatus(ctx); herr == nil {
			diskBytes = hs.DiskBytes
		}
	}
	if diskBytes > 0 && info.Size > diskBytes {
		return nil, otaErr(http.StatusBadRequest, "image_too_large",
			fmt.Sprintf("解压后镜像（%d MB）超过 eMMC 容量（%d MB）", info.Size>>20, diskBytes>>20))
	}

	if err := os.Rename(tmpName, s.stagedPath()); err != nil {
		return nil, otaErr(http.StatusInternalServerError, "storage_error", "保存固件失败："+err.Error())
	}
	keepTmp = true // 已 rename，defer 不再删除 tmpName（路径已不存在）
	st := Staged{
		Filename:   sanitizeFilename(filename),
		Size:       n,
		SHA256:     gzSHA,
		ImgSize:    info.Size,
		ImgSHA256:  info.SHA256,
		UploadedAt: time.Now().Format(time.RFC3339),
	}
	if err := s.writeMeta(st); err != nil {
		_ = os.Remove(s.stagedPath())
		return nil, otaErr(http.StatusInternalServerError, "storage_error", "写入固件信息失败："+err.Error())
	}
	return &st, nil
}

func sanitizeFilename(raw string) string {
	s := strings.ReplaceAll(raw, "\\", "/")
	s = filepath.Base(s)
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == "/" || s == ".." {
		return "firmware.img.gz"
	}
	if rs := []rune(s); len(rs) > 120 {
		s = string(rs[:120]) + "…"
	}
	return s
}

// ValidateImageFile 解压校验 .img.gz 的完整性、大小与 CC-A80 镜像布局。
func ValidateImageFile(path string, minBytes, maxBytes int64) (ImageInfo, error) {
	var info ImageInfo
	f, err := os.Open(path)
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "无法读取固件文件："+err.Error())
	}
	defer f.Close()
	gzr, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "不是有效的 gzip 压缩包（需要 .img.gz）："+err.Error())
	}
	defer gzr.Close()
	if minBytes <= 0 {
		minBytes = MinImageBytes
	}
	if maxBytes <= 0 {
		maxBytes = MaxImageBytes
	}

	head := make([]byte, headReadBytes)
	hn, err := io.ReadFull(gzr, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "解压 gzip 失败："+err.Error())
	}
	head = head[:hn]
	h := sha256.New()
	_, _ = h.Write(head)
	rest, err := io.Copy(h, gzr)
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "解压 gzip 校验失败（文件损坏或传输不完整）："+err.Error())
	}
	total := int64(hn) + rest
	info.Size = total
	info.SHA256 = hex.EncodeToString(h.Sum(nil))

	if total < minBytes {
		return info, otaErr(http.StatusBadRequest, "invalid_image",
			fmt.Sprintf("解压后镜像过小（%d MB，至少需 %d MB），可能不是完整的系统镜像", total>>20, minBytes>>20))
	}
	if total > maxBytes {
		return info, otaErr(http.StatusBadRequest, "invalid_image",
			fmt.Sprintf("解压后镜像过大（%d MB，上限 %d MB）", total>>20, maxBytes>>20))
	}
	if hn < headReadBytes {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "镜像太小，无法读取分区表")
	}
	if head[510] != 0x55 || head[511] != 0xAA {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "镜像缺少有效的 MBR 引导签名（偏移 510 应为 0x55AA）")
	}
	pe := head[446 : 446+16]
	if pe[4] != 0x83 {
		return info, otaErr(http.StatusBadRequest, "invalid_image",
			fmt.Sprintf("镜像第 1 分区类型为 0x%02x，不是 Linux 分区（0x83）", pe[4]))
	}
	lbaStart := binary.LittleEndian.Uint32(pe[8:12])
	lbaCount := binary.LittleEndian.Uint32(pe[12:16])
	if lbaStart != partStartSector {
		return info, otaErr(http.StatusBadRequest, "invalid_image",
			fmt.Sprintf("镜像第 1 分区起点扇区为 %d，不是预期的 %d（非 CC-A80 系统镜像）", lbaStart, partStartSector))
	}
	if lbaCount == 0 {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "镜像第 1 分区大小为 0")
	}
	partEnd := (int64(lbaStart) + int64(lbaCount)) * 512
	if partEnd > total {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "镜像第 1 分区超出文件末尾，镜像可能不完整")
	}
	sbOff := int64(lbaStart)*512 + 1024
	sb := head[sbOff : sbOff+256]
	if binary.LittleEndian.Uint16(sb[0x38:0x3a]) != 0xEF53 {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "第 1 分区不是 ext4 文件系统（缺少 0xEF53 魔数）")
	}
	blocksLo := binary.LittleEndian.Uint32(sb[0x04:0x08])
	logBlock := binary.LittleEndian.Uint32(sb[0x18:0x1c])
	if blocksLo == 0 || logBlock > 6 {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "ext4 超级块参数异常")
	}
	blockSize := int64(1024) << logBlock
	if int64(blocksLo)*blockSize > int64(lbaCount)*512 {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "ext4 文件系统大小超过第 1 分区大小")
	}
	labelRaw := sb[0x78 : 0x78+16]
	label := string(labelRaw)
	if i := strings.IndexByte(label, 0); i >= 0 {
		label = label[:i]
	}
	if label != "armbi_root" {
		return info, otaErr(http.StatusBadRequest, "invalid_image",
			fmt.Sprintf("ext4 卷标为 %q，不是 CC-A80 Armbian 系统镜像（armbi_root）", label))
	}
	return info, nil
}

// RemoveStaged 删除已上传固件（有待执行写入标记时拒绝）。
func (s *Service) RemoveStaged(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hc != nil && s.hc.Available() {
		hs, err := s.callHelperStatus(ctx)
		if err != nil {
			return err
		}
		if hs.PendingArmed {
			return otaErr(http.StatusConflict, "ota_pending_armed", "已写入待执行标记，无法删除固件；请先解除写入标记")
		}
	}
	if err := os.Remove(s.stagedPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return otaErr(http.StatusInternalServerError, "storage_error", "删除暂存固件失败："+err.Error())
	}
	if err := os.Remove(s.metaPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return otaErr(http.StatusInternalServerError, "storage_error", "删除固件信息失败："+err.Error())
	}
	return nil
}

// Arm 校验暂存固件摘要并调用 helper 写入 pending 标记。
func (s *Service) Arm(ctx context.Context, sha, imgSHA string) error {
	sha = normalizeSHA(sha)
	imgSHA = normalizeSHA(imgSHA)
	if !validSHA(sha) {
		return otaErr(http.StatusBadRequest, "invalid_argument", "sha256 需为 64 位十六进制字符串")
	}
	if imgSHA != "" && !validSHA(imgSHA) {
		return otaErr(http.StatusBadRequest, "invalid_argument", "img_sha256 需为 64 位十六进制字符串")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.ReadStaged()
	if st == nil {
		return otaErr(http.StatusConflict, "ota_staged_missing", "未找到已上传并校验通过的固件，请先上传 .img.gz")
	}
	if st.SHA256 != sha {
		return otaErr(http.StatusConflict, "sha256_mismatch", "确认的 sha256 与已上传固件不一致，请刷新页面后重新确认")
	}
	if imgSHA != "" && st.ImgSHA256 != imgSHA {
		return otaErr(http.StatusConflict, "sha256_mismatch", "确认的镜像 sha256 与已上传固件不一致，请刷新页面后重新确认")
	}
	if s.hc == nil || !s.hc.Available() {
		return helperclient.ErrUnavailable
	}
	var out map[string]any
	if err := s.hc.Call(ctx, &out, "ota-arm",
		"--sha256", st.SHA256,
		"--size", strconv.FormatInt(st.Size, 10),
		"--img-sha256", st.ImgSHA256,
		"--img-size", strconv.FormatInt(st.ImgSize, 10),
	); err != nil {
		return err
	}
	return nil
}

// Disarm 调用 helper 解除写入标记。
func (s *Service) Disarm(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hc == nil || !s.hc.Available() {
		return helperclient.ErrUnavailable
	}
	var out map[string]any
	return s.hc.Call(ctx, &out, "ota-disarm")
}

// Reboot 调用 helper 触发系统重启（--no-block）。
func (s *Service) Reboot(ctx context.Context) error {
	if s.hc == nil || !s.hc.Available() {
		return helperclient.ErrUnavailable
	}
	var out map[string]any
	return s.hc.Call(ctx, &out, "ota-reboot")
}
