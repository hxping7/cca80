// Package ota 实现 Web 上传固件升级（OTA）的后端服务层：
// 支持整盘镜像、仅 rootfs、仅 kernel、仅 bootloader 四类固件包，
// 暂存上传文件、校验包格式与 sha256，并调用 root helper 写入升级标记。
package ota

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"firerouter-panel/internal/envcompat"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"firerouter-panel/internal/helperclient"
)

const (
	// DefaultDir 是 p1 rootfs 上的兼容暂存目录（与旧 root helper / initramfs 约定一致）。
	DefaultDir = "/var/lib/firerouter/ota"
	// DataStagingDir 是独立数据分区 p2 上的首选暂存目录（空间充足且重启后保留）。
	DataStagingDir = "/mnt/firerouter-data/ota"
	// StagedFileName 是整盘固件暂存文件名。
	StagedFileName = "firmware.img.gz"
	// MetaFileName 是暂存固件元数据文件名。
	MetaFileName = "meta.json"

	// 升级类型（部件/分区粒度）。
	KindFull   = "full"   // 整盘镜像：raw bootloader + MBR + p1 rootfs
	KindRootfs = "rootfs" // 仅改写 p1 rootfs 分区，保留 raw bootloader 与 MBR 分区表
	KindKernel = "kernel" // 仅替换 /boot 内核/DTB/initrd 与 /lib/modules/<kver>
	KindBoot   = "boot"   // 仅更新 raw bootloader 区域（sector 16..8191），保留 MBR 分区表

	StagedFileFull   = "firmware.img.gz"
	StagedFileRootfs = "rootfs.img.gz"
	StagedFileKernel = "kernel.tar.gz"
	StagedFileBoot   = "boot.img.gz"

	// MaxUploadBytes 是单个压缩固件包的大小上限（1.5 GiB）。
	MaxUploadBytes int64 = 1536 << 20
	// MinImageBytes 是解压后镜像的最小尺寸（512 MiB），防止误传小文件。
	// 裁剪后的 CC-A80 镜像约 1 GiB 左右（低于原 2 GiB 分区大小），下限保留充足余量。
	MinImageBytes int64 = 512 << 20
	// MaxImageBytes 是解压后镜像的最大尺寸（4 GiB）。
	MaxImageBytes int64 = 4 << 30
	// MaxKernelBundleBytes 是内核组件包解压后的最大字节数（1 GiB）。
	MaxKernelBundleBytes int64 = 1 << 30
	// FreeSpaceReserve 上传前为文件系统预留的安全余量。
	FreeSpaceReserve int64 = 128 << 20

	partStartSector = 8192
	headReadBytes   = 6 << 20 // 覆盖 MBR + p1 起点后的 ext4 超级块（约 4.2MB）

	// BootPayloadOffset 是 raw bootloader 有效区起点（sector 16，避开 MBR sector 0）。
	BootPayloadOffset int64 = 8192
	// BootPayloadBytes 是 raw bootloader 载荷长度（sector 16..8191，共 4 MiB - 8 KiB）。
	BootPayloadBytes int64 = (4 << 20) - BootPayloadOffset

	KernelManifestVersion = 1
	KernelBoardName       = "cubieboard4"
	KernelBoardDTB        = "sun9i-a80-cubieboard4.dtb"
)

var supportedKinds = []string{KindFull, KindRootfs, KindKernel, KindBoot}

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
	Kind          string `json:"kind"`
	KernelRelease string `json:"kernel_release,omitempty"`
	Filename      string `json:"filename"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	ImgSize       int64  `json:"img_size"`
	ImgSHA256     string `json:"img_sha256"`
	UploadedAt    string `json:"uploaded_at"`
}

// RestoreResult 是上次 OTA 升级/配置恢复的结果（helper ota-status.last_restore）。
type RestoreResult struct {
	Mode           string   `json:"mode,omitempty"`
	KernelRelease  string   `json:"kernel_release,omitempty"`
	Status         string   `json:"status"`
	Time           string   `json:"time"`
	RestoredFiles  int      `json:"restored_files"`
	AccountsMerged bool     `json:"accounts_merged"`
	DataPreserved  bool     `json:"data_preserved,omitempty"`
	DataMount      string   `json:"data_mount,omitempty"`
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
	SupportedKinds  []string       `json:"supported_kinds"`
	MaxUploadBytes  int64          `json:"max_upload_bytes"`
	MinImageBytes   int64          `json:"min_image_bytes"`
	MaxImageBytes   int64          `json:"max_image_bytes"`
}

// ImageInfo 是解压后镜像/组件载荷的校验结果。
type ImageInfo struct {
	Kind          string
	KernelRelease string
	Size          int64
	SHA256        string
}

// KernelManifest 是 kernel.tar.gz 根目录的 manifest.json。
type KernelManifest struct {
	Format        int    `json:"format"`
	Kind          string `json:"kind"`
	Board         string `json:"board"`
	KernelRelease string `json:"kernel_release"`
}

// Service OTA 服务。
type Service struct {
	hc            *helperclient.Client
	dir           string
	minImageBytes int64
	maxImageBytes int64
	mu            sync.Mutex

	progressMu      sync.RWMutex
	progress        UploadProgress
	progressStarted time.Time
}

// New 使用默认/环境变量配置构造服务。
func New(hc *helperclient.Client) *Service {
	dir := strings.TrimSpace(envcompat.Get("FIREROUTER_OTA_DIR"))
	if dir == "" {
		dir = resolveStagingDir(DataStagingDir, DefaultDir)
	}
	minBytes := MinImageBytes
	if raw := strings.TrimSpace(envcompat.Get("FIREROUTER_OTA_MIN_IMAGE_BYTES")); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v >= 1<<20 && v <= MaxImageBytes {
			minBytes = v
		}
	}
	return NewWithOptions(hc, dir, minBytes, MaxImageBytes)
}

// resolveStagingDir 优先选择可写的独立数据分区暂存目录，否则回退到 p1 兼容目录。
func resolveStagingDir(preferred, fallback string) string {
	if fi, err := os.Stat(preferred); err == nil && fi.IsDir() {
		f, err := os.CreateTemp(preferred, ".rw-probe-*")
		if err == nil {
			name := f.Name()
			_ = f.Close()
			_ = os.Remove(name)
			return preferred
		}
	}
	return fallback
}

// NewWithOptions 允许测试指定目录与镜像尺寸上下限。
func NewWithOptions(hc *helperclient.Client, dir string, minBytes, maxBytes int64) *Service {
	svc := &Service{hc: hc, dir: dir, minImageBytes: minBytes, maxImageBytes: maxBytes}
	svc.progress.Phase = "idle"
	return svc
}

// Dir 返回暂存目录。
func (s *Service) Dir() string { return s.dir }

func (s *Service) metaPath() string { return filepath.Join(s.dir, MetaFileName) }

// StagedFileNameForKind 返回指定升级类型的暂存文件名（与 helper/initramfs 约定一致）。
func StagedFileNameForKind(kind string) string {
	switch kind {
	case KindRootfs:
		return StagedFileRootfs
	case KindKernel:
		return StagedFileKernel
	case KindBoot:
		return StagedFileBoot
	default:
		return StagedFileFull
	}
}

func (s *Service) stagedPathForKind(kind string) string {
	return filepath.Join(s.dir, StagedFileNameForKind(kind))
}

func validKind(kind string) bool {
	for _, k := range supportedKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// DetectKind 根据上传文件名判断升级包类型。
func DetectKind(filename string) string {
	n := strings.ToLower(strings.TrimSpace(filename))
	switch {
	case strings.HasSuffix(n, ".rootfs.img.gz"):
		return KindRootfs
	case strings.HasSuffix(n, ".kernel.tar.gz"):
		return KindKernel
	case strings.HasSuffix(n, ".boot.img.gz"):
		return KindBoot
	case strings.HasSuffix(n, ".img.gz"):
		return KindFull
	}
	return ""
}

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

// ValidKernelRelease 校验内核 release 字符串（同时用作路径段，禁止斜杠/..）。
func ValidKernelRelease(rel string) bool {
	if len(rel) == 0 || len(rel) > 64 {
		return false
	}
	for i := 0; i < len(rel); i++ {
		c := rel[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '+' || c == '-'
		if !ok {
			return false
		}
		if i == 0 && (c == '.' || c == '-' || c == '+') {
			return false
		}
	}
	return !strings.Contains(rel, "..")
}

// Status 汇总 helper 状态与本地上传元数据。
func (s *Service) Status(ctx context.Context) (Status, error) {
	st := Status{
		SupportedKinds: append([]string(nil), supportedKinds...),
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
	if json.Unmarshal(raw, &st) != nil {
		return nil
	}
	if st.Kind == "" {
		// 兼容旧单模式 meta.json（无 kind 字段 = 整盘镜像）。
		st.Kind = KindFull
	}
	if !validKind(st.Kind) || st.SHA256 == "" || st.Size <= 0 || st.ImgSHA256 == "" || st.ImgSize <= 0 {
		return nil
	}
	if st.Kind == KindKernel && !ValidKernelRelease(st.KernelRelease) {
		return nil
	}
	fi, err := os.Stat(s.stagedPathForKind(st.Kind))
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

func (s *Service) removeOtherStagedFiles(keepKind string) {
	for _, k := range supportedKinds {
		if k == keepKind {
			continue
		}
		_ = os.Remove(s.stagedPathForKind(k))
	}
}

// StageUpload 流式保存并校验上传的固件/组件包。
// 支持 .img.gz（整盘）、.rootfs.img.gz、.kernel.tar.gz、.boot.img.gz。
func (s *Service) StageUpload(ctx context.Context, src io.Reader, filename, expectedSHA string, contentLength, maxBytes int64) (st *Staged, retErr error) {
	progressStarted := false
	progressFinished := false
	defer func() {
		if progressStarted && !progressFinished {
			msg := "上传或校验失败"
			if retErr != nil {
				msg = retErr.Error()
			}
			s.finishProgressError(msg)
		}
	}()
	if maxBytes <= 0 {
		maxBytes = MaxUploadBytes
	}
	expectedSHA = normalizeSHA(expectedSHA)
	if expectedSHA != "" && !validSHA(expectedSHA) {
		return nil, otaErr(http.StatusBadRequest, "invalid_argument", "期望的 sha256 需为 64 位十六进制字符串")
	}
	kind := DetectKind(filename)
	if kind == "" {
		return nil, otaErr(http.StatusBadRequest, "invalid_filename",
			"不支持的升级包文件名：仅支持 .img.gz（整盘）、.rootfs.img.gz、.kernel.tar.gz、.boot.img.gz")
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
			if kind == KindKernel || kind == KindBoot {
				need = 64 << 20
			} else {
				need = 768 << 20 // 未知长度时按典型压缩镜像大小保守估算
			}
		}
		if hs.FreeBytes > 0 && hs.FreeBytes < need+FreeSpaceReserve {
			return nil, otaErr(http.StatusInsufficientStorage, "insufficient_space",
				fmt.Sprintf("OTA 暂存空间不足：可用 %d MB，需要约 %d MB", hs.FreeBytes>>20, (need+FreeSpaceReserve)>>20))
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

	safeName := sanitizeFilename(filename)
	s.beginProgress(kind, safeName, contentLength)
	progressStarted = true

	hasher := sha256.New()
	var copySrc io.Reader = io.LimitReader(src, maxBytes+1)
	copySrc = newProgressReader(copySrc, contentLength, func(done, _ int64) { s.updateReceivingProgress(done) })
	n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), copySrc)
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

	s.beginValidationProgress(kind, safeName, n)
	var info ImageInfo
	var vErr error
	vp := s.updateValidationProgress
	switch kind {
	case KindRootfs:
		info, vErr = ValidateRootfsImageFileWithProgress(tmpName, s.minImageBytes, s.maxImageBytes, vp)
	case KindKernel:
		info, vErr = ValidateKernelBundleWithProgress(tmpName, vp)
	case KindBoot:
		info, vErr = ValidateBootImageWithProgress(tmpName, vp)
	default:
		info, vErr = ValidateImageFileWithProgress(tmpName, s.minImageBytes, s.maxImageBytes, vp)
	}
	if vErr != nil {
		var oe *Error
		if errors.As(vErr, &oe) {
			return nil, oe
		}
		return nil, otaErr(http.StatusBadRequest, "invalid_image", "固件校验失败："+vErr.Error())
	}
	info.Kind = kind
	s.finishValidationProgress(n)

	var diskBytes int64
	if s.hc != nil && s.hc.Available() {
		if hs, herr := s.callHelperStatus(ctx); herr == nil {
			diskBytes = hs.DiskBytes
		}
	}
	if diskBytes > 0 {
		switch kind {
		case KindFull:
			if info.Size > diskBytes {
				return nil, otaErr(http.StatusBadRequest, "image_too_large",
					fmt.Sprintf("解压后镜像（%d MB）超过 eMMC 容量（%d MB）", info.Size>>20, diskBytes>>20))
			}
		case KindRootfs:
			if maxPart := diskBytes - BootPayloadOffset; maxPart > 0 && info.Size > maxPart {
				return nil, otaErr(http.StatusBadRequest, "image_too_large",
					fmt.Sprintf("rootfs 分区镜像（%d MB）超过 eMMC 可用 p1 容量（%d MB）", info.Size>>20, maxPart>>20))
			}
		}
	}

	targetPath := s.stagedPathForKind(kind)
	if err := os.Rename(tmpName, targetPath); err != nil {
		return nil, otaErr(http.StatusInternalServerError, "storage_error", "保存固件失败："+err.Error())
	}
	keepTmp = true // 已 rename，defer 不再删除 tmpName（路径已不存在）
	st = &Staged{
		Kind:          kind,
		KernelRelease: info.KernelRelease,
		Filename:      safeName,
		Size:          n,
		SHA256:        gzSHA,
		ImgSize:       info.Size,
		ImgSHA256:     info.SHA256,
		UploadedAt:    time.Now().Format(time.RFC3339),
	}
	if err := s.writeMeta(*st); err != nil {
		_ = os.Remove(targetPath)
		return nil, otaErr(http.StatusInternalServerError, "storage_error", "写入固件信息失败："+err.Error())
	}
	s.removeOtherStagedFiles(kind)
	s.finishProgressDone(st.Filename, st.Size)
	progressFinished = true
	return st, nil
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

func validateImageSize(total, minBytes, maxBytes int64) error {
	if total < minBytes {
		return otaErr(http.StatusBadRequest, "invalid_image",
			fmt.Sprintf("解压后镜像过小（%d MB，至少需 %d MB），可能不是完整的系统镜像", total>>20, minBytes>>20))
	}
	if total > maxBytes {
		return otaErr(http.StatusBadRequest, "invalid_image",
			fmt.Sprintf("解压后镜像过大（%d MB，上限 %d MB）", total>>20, maxBytes>>20))
	}
	return nil
}

// ValidateImageFile 解压校验 .img.gz 的完整性、大小与 CC-A80 镜像布局。
func ValidateImageFile(path string, minBytes, maxBytes int64) (ImageInfo, error) {
	return ValidateImageFileWithProgress(path, minBytes, maxBytes, nil)
}

// ValidateImageFileWithProgress 与 ValidateImageFile 相同，并在解压校验过程中回调压缩包读取进度。
func ValidateImageFileWithProgress(path string, minBytes, maxBytes int64, onProgress ProgressFunc) (ImageInfo, error) {
	var info ImageInfo
	f, err := os.Open(path)
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "无法读取固件文件："+err.Error())
	}
	defer f.Close()
	gzr, err := gzip.NewReader(bufio.NewReaderSize(fileProgressReader(f, onProgress), 1<<20))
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

	if err := validateImageSize(total, minBytes, maxBytes); err != nil {
		return info, err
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
	label := ext4Label(sb)
	if label != "armbi_root" {
		return info, otaErr(http.StatusBadRequest, "invalid_image",
			fmt.Sprintf("ext4 卷标为 %q，不是 CC-A80 Armbian 系统镜像（armbi_root）", label))
	}
	return info, nil
}

func ext4Label(sb []byte) string {
	labelRaw := sb[0x78 : 0x78+16]
	label := string(labelRaw)
	if i := strings.IndexByte(label, 0); i >= 0 {
		label = label[:i]
	}
	return label
}

// ValidateRootfsImageFile 校验纯 ext4 分区镜像（.rootfs.img.gz，offset 0 即 p1 文件系统起点）。
func ValidateRootfsImageFile(path string, minBytes, maxBytes int64) (ImageInfo, error) {
	return ValidateRootfsImageFileWithProgress(path, minBytes, maxBytes, nil)
}

// ValidateRootfsImageFileWithProgress 与 ValidateRootfsImageFile 相同，并回调压缩包读取进度。
func ValidateRootfsImageFileWithProgress(path string, minBytes, maxBytes int64, onProgress ProgressFunc) (ImageInfo, error) {
	var info ImageInfo
	f, err := os.Open(path)
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "无法读取 rootfs 文件："+err.Error())
	}
	defer f.Close()
	gzr, err := gzip.NewReader(bufio.NewReaderSize(fileProgressReader(f, onProgress), 1<<20))
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "不是有效的 gzip 压缩包（需要 .rootfs.img.gz）："+err.Error())
	}
	defer gzr.Close()
	if minBytes <= 0 {
		minBytes = MinImageBytes
	}
	if maxBytes <= 0 {
		maxBytes = MaxImageBytes
	}
	const sbHead = 4096
	head := make([]byte, sbHead)
	hn, err := io.ReadFull(gzr, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "解压 rootfs gzip 失败："+err.Error())
	}
	head = head[:hn]
	h := sha256.New()
	_, _ = h.Write(head)
	rest, err := io.Copy(h, gzr)
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "解压 rootfs gzip 校验失败（文件损坏或传输不完整）："+err.Error())
	}
	total := int64(hn) + rest
	info.Size = total
	info.SHA256 = hex.EncodeToString(h.Sum(nil))
	if err := validateImageSize(total, minBytes, maxBytes); err != nil {
		return info, err
	}
	if hn < 2048 {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "rootfs 镜像太小，无法读取 ext4 超级块")
	}
	sb := head[1024 : 1024+256]
	if binary.LittleEndian.Uint16(sb[0x38:0x3a]) != 0xEF53 {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "rootfs 镜像不是 ext4 文件系统（缺少 0xEF53 魔数）")
	}
	blocksLo := binary.LittleEndian.Uint32(sb[0x04:0x08])
	logBlock := binary.LittleEndian.Uint32(sb[0x18:0x1c])
	if blocksLo == 0 || logBlock > 6 {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "rootfs ext4 超级块参数异常")
	}
	blockSize := int64(1024) << logBlock
	fsBytes := int64(blocksLo) * blockSize
	if fsBytes > total {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "rootfs ext4 文件系统大小超过镜像文件大小，镜像可能不完整")
	}
	if label := ext4Label(sb); label != "armbi_root" {
		return info, otaErr(http.StatusBadRequest, "invalid_image",
			fmt.Sprintf("rootfs ext4 卷标为 %q，不是 CC-A80 Armbian 系统镜像（armbi_root）", label))
	}
	return info, nil
}

// ValidateBootImage 校验 raw bootloader 载荷包（sector 16..8191，不含 MBR sector 0）。
func ValidateBootImage(path string) (ImageInfo, error) {
	return ValidateBootImageWithProgress(path, nil)
}

// ValidateBootImageWithProgress 与 ValidateBootImage 相同，并回调压缩包读取进度。
func ValidateBootImageWithProgress(path string, onProgress ProgressFunc) (ImageInfo, error) {
	var info ImageInfo
	f, err := os.Open(path)
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "无法读取 boot 载荷文件："+err.Error())
	}
	defer f.Close()
	gzr, err := gzip.NewReader(bufio.NewReaderSize(fileProgressReader(f, onProgress), 1<<20))
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "不是有效的 gzip 压缩包（需要 .boot.img.gz）："+err.Error())
	}
	defer gzr.Close()
	payload, err := io.ReadAll(io.LimitReader(gzr, BootPayloadBytes+1))
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "解压 bootloader gzip 失败："+err.Error())
	}
	if int64(len(payload)) != BootPayloadBytes {
		return info, otaErr(http.StatusBadRequest, "invalid_image",
			fmt.Sprintf("bootloader 载荷大小为 %d 字节，应为 %d 字节（sector 16..8191）", len(payload), BootPayloadBytes))
	}
	if string(payload[4:12]) != "eGON.BT0" {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "bootloader 载荷缺少全志 eGON.BT0 头（偏移 4）")
	}
	h := sha256.Sum256(payload)
	info.Size = int64(len(payload))
	info.SHA256 = hex.EncodeToString(h[:])
	return info, nil
}

func normalizeArchiveRel(name string) (string, bool) {
	rel := strings.TrimPrefix(name, "./")
	rel = strings.TrimSuffix(rel, "/")
	if rel == "" || rel == "." || strings.Contains(rel, "\\") || strings.HasPrefix(rel, "/") {
		return "", false
	}
	rel = path.Clean(rel)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.Contains(rel, "/../") {
		return "", false
	}
	return rel, true
}

func kernelBundlePathAllowed(rel, release string) bool {
	if rel == "boot" || rel == "lib" || rel == "lib/modules" {
		return true
	}
	if strings.HasPrefix(rel, "boot/") {
		return true
	}
	modRoot := "lib/modules/" + release
	return rel == modRoot || strings.HasPrefix(rel, modRoot+"/")
}

// ValidateKernelBundle 校验 .kernel.tar.gz 的结构、manifest、必需文件与归档 sha256。
func ValidateKernelBundle(path string) (ImageInfo, error) {
	return ValidateKernelBundleWithProgress(path, nil)
}

// ValidateKernelBundleWithProgress 与 ValidateKernelBundle 相同，并回调压缩包读取进度。
func ValidateKernelBundleWithProgress(path string, onProgress ProgressFunc) (ImageInfo, error) {
	var info ImageInfo
	f, err := os.Open(path)
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "无法读取 kernel 升级包："+err.Error())
	}
	defer f.Close()
	gzr, err := gzip.NewReader(bufio.NewReaderSize(fileProgressReader(f, onProgress), 1<<20))
	if err != nil {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "kernel 升级包不是有效的 gzip 压缩包（需要 .kernel.tar.gz）："+err.Error())
	}
	defer gzr.Close()
	h := sha256.New()
	tee := io.TeeReader(gzr, h)
	tr := tar.NewReader(tee)

	invalid := func(format string, args ...any) (ImageInfo, error) {
		return info, otaErr(http.StatusBadRequest, "invalid_image", "kernel 升级包校验失败："+fmt.Sprintf(format, args...))
	}

	hdr, err := tr.Next()
	if err != nil {
		return invalid("读取 manifest.json 失败：%v", err)
	}
	fname, ok := normalizeArchiveRel(hdr.Name)
	if !ok || fname != "manifest.json" || (hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA) {
		return invalid("第一个条目必须是 manifest.json")
	}
	if hdr.Size <= 0 || hdr.Size > 64<<10 {
		return invalid("manifest.json 大小异常")
	}
	rawManifest, err := io.ReadAll(io.LimitReader(tr, 64<<10))
	if err != nil || int64(len(rawManifest)) != hdr.Size {
		return invalid("读取 manifest.json 失败")
	}
	var manifest KernelManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		return invalid("manifest.json 不是合法 JSON：%v", err)
	}
	if manifest.Format != KernelManifestVersion || manifest.Kind != KindKernel {
		return invalid("manifest 的 format/kind 不受支持（需要 format=%d, kind=kernel）", KernelManifestVersion)
	}
	if manifest.Board != "" && manifest.Board != KernelBoardName {
		return invalid("升级包属于板型 %q，不是 %s", manifest.Board, KernelBoardName)
	}
	if !ValidKernelRelease(manifest.KernelRelease) {
		return invalid("manifest 的 kernel_release 非法：%q", manifest.KernelRelease)
	}
	rel := manifest.KernelRelease
	info.Kind = KindKernel
	info.KernelRelease = rel

	expectedLinks := map[string]string{
		"boot/zImage":  "vmlinuz-" + rel,
		"boot/uInitrd": "uInitrd-" + rel,
		"boot/dtb":     "dtb-" + rel,
	}
	seenReg := map[string]bool{}
	seenLink := map[string]bool{}
	var extracted int64
	entries := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return invalid("读取 tar 失败：%v", err)
		}
		entries++
		if entries > 20000 {
			return invalid("归档条目过多")
		}
		relPath, ok := normalizeArchiveRel(hdr.Name)
		if !ok {
			return invalid("归档包含非法路径：%s", hdr.Name)
		}
		if relPath == "manifest.json" {
			return invalid("manifest.json 重复或位置异常")
		}
		if !kernelBundlePathAllowed(relPath, rel) {
			return invalid("归档包含不允许的路径：%s", relPath)
		}
		if seenReg[relPath] || seenLink[relPath] {
			return invalid("归档条目重复：%s", relPath)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			// 目录条目仅允许在允许前缀下，无需读取内容。
		case tar.TypeReg, tar.TypeRegA:
			if hdr.Size < 0 || extracted+hdr.Size > MaxKernelBundleBytes {
				return invalid("解压后大小超过上限（%d MB）", MaxKernelBundleBytes>>20)
			}
			n, err := io.Copy(io.Discard, tr)
			if err != nil || n != hdr.Size {
				return invalid("读取 %s 失败", relPath)
			}
			extracted += n
			seenReg[relPath] = true
		case tar.TypeSymlink:
			want, isExpected := expectedLinks[relPath]
			if !isExpected || hdr.Linkname != want {
				return invalid("不允许的符号链接：%s -> %s", relPath, hdr.Linkname)
			}
			seenLink[relPath] = true
		default:
			return invalid("不支持的 tar 条目类型 %d（%s）", hdr.Typeflag, relPath)
		}
	}
	// 读取剩余 gzip 尾部，触发完整性与 CRC 校验。
	if _, err := io.Copy(io.Discard, tee); err != nil {
		return invalid("gzip 校验失败：%v", err)
	}
	for p := range expectedLinks {
		if !seenLink[p] {
			return invalid("缺少符号链接 %s", p)
		}
	}
	required := []string{
		"boot/vmlinuz-" + rel,
		"boot/uInitrd-" + rel,
		"boot/initrd.img-" + rel,
		"boot/dtb-" + rel + "/" + KernelBoardDTB,
		"lib/modules/" + rel + "/modules.dep",
	}
	for _, p := range required {
		if !seenReg[p] {
			return invalid("缺少必需文件 %s", p)
		}
	}
	info.Size = extracted
	info.SHA256 = hex.EncodeToString(h.Sum(nil))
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
	for _, k := range supportedKinds {
		if err := os.Remove(s.stagedPathForKind(k)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return otaErr(http.StatusInternalServerError, "storage_error", "删除暂存固件失败："+err.Error())
		}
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
		return otaErr(http.StatusConflict, "ota_staged_missing", "未找到已上传并校验通过的固件，请先上传升级包")
	}
	if st.SHA256 != sha {
		return otaErr(http.StatusConflict, "sha256_mismatch", "确认的 sha256 与已上传固件不一致，请刷新页面后重新确认")
	}
	if imgSHA != "" && st.ImgSHA256 != imgSHA {
		return otaErr(http.StatusConflict, "sha256_mismatch", "确认的载荷 sha256 与已上传固件不一致，请刷新页面后重新确认")
	}
	if s.hc == nil || !s.hc.Available() {
		return helperclient.ErrUnavailable
	}
	args := []string{
		"--kind", st.Kind,
		"--sha256", st.SHA256,
		"--size", strconv.FormatInt(st.Size, 10),
		"--img-sha256", st.ImgSHA256,
		"--img-size", strconv.FormatInt(st.ImgSize, 10),
	}
	if st.KernelRelease != "" {
		args = append(args, "--kernel-release", st.KernelRelease)
	}
	var out map[string]any
	// ota-arm 会在板端重新读取并计算数 GB 暂存包的 sha256，A80 上可超过 helper 默认 45s 超时。
	if err := s.hc.CallWithTimeout(ctx, 6*time.Minute, &out, "ota-arm", args...); err != nil {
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
