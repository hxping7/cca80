package music

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

var (
	errTrackChanged = errors.New("station track changed")
	errTrackEnded   = errors.New("station track ended")
)

type streamWriteError struct{ err error }

func (e *streamWriteError) Error() string { return e.err.Error() }
func (e *streamWriteError) Unwrap() error { return e.err }

func sanitizeHeader(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == 0 || r == 0x7f || r < 0x20 {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > 512 {
		s = s[:512]
	}
	return s
}

func sanitizeQuery(s string) string {
	return sanitizeHeader(s)
}

func setStationStreamHeaders(h http.Header, meta StationStreamInfo) {
	h.Set("Content-Type", "audio/mpeg")
	h.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	h.Set("Pragma", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "icy-name, icy-description, icy-br, X-Now-Playing")
	name := sanitizeHeader(meta.Name)
	if name == "" {
		name = "FireRouter Radio"
	}
	h.Set("icy-name", name)
	now := name
	if meta.TrackTitle != "" {
		now = meta.TrackTitle
		if meta.TrackArtist != "" {
			now += " - " + meta.TrackArtist
		}
	}
	h.Set("icy-description", sanitizeHeader(now))
	h.Set("X-Now-Playing", sanitizeHeader(now))
	if meta.BitrateKbps > 0 {
		h.Set("icy-br", strconv.Itoa(meta.BitrateKbps))
	}
}

// OpenStationStream 打开自建电台的连续 MP3 流（实时节流、共享时间线、自动切下一首并循环）。
// 返回错误仅发生在尚未写出响应头之前，由 HTTP 层映射为 JSON 错误。
func (s *Service) OpenStationStream(w http.ResponseWriter, r *http.Request, id string) error {
	meta, err := s.StationStreamMeta(id)
	if err != nil {
		return err
	}
	if !meta.Running {
		return stationErr("station_stopped", "电台未开播")
	}
	rt := s.getRuntime(id)
	if rt == nil {
		return stationErr("station_stopped", "电台未开播")
	}
	h := w.Header()
	setStationStreamHeaders(h, meta)
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return nil
	}
	state, ch, ok := rt.joinStream()
	if !ok {
		return stationErr("station_stopped", "电台未开播")
	}
	defer rt.leaveStream()

	ctx := r.Context()
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	for {
		if !state.running || state.path == "" {
			return nil
		}
		err := streamTrackOnce(ctx, w, flusher, state, ch)
		if ctx.Err() != nil {
			return nil
		}
		var we *streamWriteError
		if errors.As(err, &we) {
			return nil // 客户端断开/写入失败
		}
		// 无论是正常播完、被切歌还是读文件失败：取最新状态；若曲目未切换则等待调度器推进/停止。
		next, nch, ok := rt.currentState()
		if !ok {
			return nil
		}
		if next.serial == state.serial {
			select {
			case <-ctx.Done():
				return nil
			case <-nch:
			}
			next, nch, ok = rt.currentState()
			if !ok {
				return nil
			}
		}
		state, ch = next, nch
	}
}

// streamTrackOnce 从当前曲目时间线对应位置开始，按实时字节率节流输出到连接。
func streamTrackOnce(ctx context.Context, w http.ResponseWriter, flusher http.Flusher, state listenerState, ch <-chan struct{}) error {
	f, err := os.Open(state.path)
	if err != nil {
		return err
	}
	defer f.Close()
	info := state.info
	if info.BytesPerSec <= 0 || info.Duration <= 0 {
		return errors.New("invalid mp3 info")
	}
	elapsed := time.Since(state.startedAt).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed >= info.Duration {
		return errTrackEnded
	}
	offset := int64(elapsed * info.BytesPerSec)
	if info.CBR && info.FrameLen > 0 {
		frameLen := int64(info.FrameLen)
		offset = (offset / frameLen) * frameLen
	}
	if offset < 0 {
		offset = 0
	}
	if offset > info.AudioBytes {
		offset = info.AudioBytes
	}
	absStart := info.AudioStart + offset
	if _, err := f.Seek(absStart, io.SeekStart); err != nil {
		return err
	}

	const chunkSize = 4096
	buf := make([]byte, chunkSize)
	bytesSent := offset
	remaining := info.AudioBytes - offset
	for remaining > 0 {
		// 优先响应断连/切歌/停止
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
			return errTrackChanged
		default:
		}
		want := int64(chunkSize)
		if remaining < want {
			want = remaining
		}
		// 按共享时间线对齐：偏移 bytesSent 的字节应在 startedAt + bytesSent/BytesPerSec 时刻发出。
		// 中途加入时该时刻早于当前时间，第一块立即发出；随后每块按真实时间节流。
		target := state.startedAt.Add(time.Duration(float64(bytesSent) / info.BytesPerSec * float64(time.Second)))
		if d := time.Until(target); d > 0 {
			timer := time.NewTimer(d)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-ch:
				timer.Stop()
				return errTrackChanged
			}
		}
		n, rerr := f.Read(buf[:want])
		if n > 0 {
			written, werr := w.Write(buf[:n])
			if werr != nil {
				return &streamWriteError{err: werr}
			}
			if written < n {
				return &streamWriteError{err: io.ErrShortWrite}
			}
			if flusher != nil {
				flusher.Flush()
			}
			bytesSent += int64(n)
			remaining -= int64(n)
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return errTrackEnded
			}
			return rerr
		}
	}
	return errTrackEnded
}

// StreamDescription 用于日志/调试的流说明（避免暴露文件系统路径）。
func StreamDescription(meta StationStreamInfo) string {
	return fmt.Sprintf("station=%s running=%v bitrate=%dkbps", meta.ID, meta.Running, meta.BitrateKbps)
}
