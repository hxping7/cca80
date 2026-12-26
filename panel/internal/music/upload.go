package music

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// 上传限制：单文件 100 MiB、单次最多 20 个、单次请求总计 512 MiB。
const (
	MaxUploadFileSize  int64 = 100 << 20
	MaxUploadFiles           = 20
	MaxUploadTotalSize int64 = 512 << 20
)

// UploadError 携带稳定的错误码，便于 API 层区分 400 / 413。
type UploadError struct {
	Code    string
	Message string
}

func (e *UploadError) Error() string { return e.Message }

// SavedUpload 单个上传文件落地信息。
type SavedUpload struct {
	Name  string
	Size  int64
	Track Track
}

// SanitizeUploadName 清洗上传文件名：去目录/路径分隔符、拒绝控制字符、
// 小写化扩展名并校验音频类型，限制长度，杜绝路径穿越。
func SanitizeUploadName(raw string) (string, error) {
	if raw == "" {
		return "", &UploadError{"invalid_filename", "文件名为空"}
	}
	if !utf8.ValidString(raw) {
		return "", &UploadError{"invalid_filename", "文件名编码非法"}
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", &UploadError{"invalid_filename", "文件名包含控制字符"}
		}
	}
	// 同时兼容 Windows 反斜杠路径（如 C:\fakepath\song.mp3）与 Unix 路径。
	s := strings.ReplaceAll(raw, "\\", "/")
	s = path.Base(s)
	s = strings.TrimSpace(s)
	hadLeadingDot := strings.HasPrefix(s, ".")
	s = strings.TrimLeft(s, ".")
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\`) {
		return "", &UploadError{"invalid_filename", "文件名非法"}
	}
	origExt := filepath.Ext(s)
	ext := strings.ToLower(origExt)
	if ext == "" {
		if hadLeadingDot {
			return "", &UploadError{"invalid_filename", "文件名非法"}
		}
		return "", &UploadError{"unsupported_type", "不支持的文件类型（需带音频扩展名）"}
	}
	if !audioExts[ext] {
		return "", &UploadError{"unsupported_type", "不支持的音频格式，仅支持 mp3/flac/wav/ogg/m4a/aac/opus"}
	}
	stem := strings.TrimSuffix(s, origExt)
	stem = strings.TrimRight(stem, ". ")
	if stem == "" {
		return "", &UploadError{"invalid_filename", "文件名非法"}
	}
	name := stem + ext
	if len(name) > 180 {
		stem = truncateUTF8(stem, 180-len(ext))
		stem = strings.TrimRight(stem, ". ")
		if stem == "" {
			return "", &UploadError{"invalid_filename", "文件名非法"}
		}
		name = stem + ext
	}
	return name, nil
}

func truncateUTF8(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

// SaveUpload 流式保存一个上传文件到 <data>/music/，不覆盖已有同名文件
// （自动追加 " (n)" 后缀），返回落盘文件名、大小与曲目信息。
// 调用方在所有文件保存完毕后调用 Refresh() 以刷新曲库缓存。
func (s *Service) SaveUpload(rawName string, r io.Reader, maxBytes int64) (*SavedUpload, error) {
	name, err := SanitizeUploadName(rawName)
	if err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = MaxUploadFileSize
	}
	dir := filepath.Join(s.dataDir, "music")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".upload-*.tmp")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	n, copyErr := io.Copy(tmp, io.LimitReader(r, maxBytes+1))
	if copyErr != nil {
		tmp.Close()
		return nil, copyErr
	}
	if n > maxBytes {
		tmp.Close()
		return nil, &UploadError{"file_too_large", fmt.Sprintf("文件超过 %d MB", maxBytes>>20)}
	}
	if n == 0 {
		tmp.Close()
		return nil, &UploadError{"empty_file", "文件为空"}
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}

	ext := strings.ToLower(filepath.Ext(name))
	stem := strings.TrimSuffix(name, ext)
	for i := 0; i < 10000; i++ {
		cand := name
		if i > 0 {
			cand = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		dest := filepath.Join(dir, cand)
		rel, relErr := filepath.Rel(dir, dest)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, &UploadError{"invalid_filename", "文件名非法"}
		}
		linkErr := os.Link(tmpName, dest)
		if linkErr == nil {
			return &SavedUpload{Name: cand, Size: n, Track: buildTrack(dest, "local", ext, n)}, nil
		}
		if errors.Is(linkErr, fs.ErrExist) {
			continue
		}
		// 某些文件系统不支持硬链接：退回 O_EXCL 创建后复制内容。
		src, openErr := os.Open(tmpName)
		if openErr != nil {
			return nil, openErr
		}
		out, createErr := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if createErr != nil {
			src.Close()
			if errors.Is(createErr, fs.ErrExist) {
				continue
			}
			return nil, createErr
		}
		_, cpErr := io.Copy(out, src)
		src.Close()
		closeErr := out.Close()
		if cpErr != nil {
			os.Remove(dest)
			return nil, cpErr
		}
		if closeErr != nil {
			os.Remove(dest)
			return nil, closeErr
		}
		return &SavedUpload{Name: cand, Size: n, Track: buildTrack(dest, "local", ext, n)}, nil
	}
	return nil, &UploadError{"save_failed", "同名文件过多，保存失败"}
}

// RemoveSaved 删除本次请求已落盘的上传文件（仅在请求中途失败时清理用）。
func (s *Service) RemoveSaved(name string) {
	if name == "" || strings.ContainsAny(name, `/\`) {
		return
	}
	if !audioExts[strings.ToLower(filepath.Ext(name))] {
		return
	}
	_ = os.Remove(filepath.Join(s.dataDir, "music", name))
}
