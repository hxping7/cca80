package ota

import (
	"io"
	"os"
	"time"
)

// UploadProgress 描述当前/最近一次上传与板端解压校验进度。
// Phase 取值：idle / receiving / validating / finishing / done / error。
type UploadProgress struct {
	Active    bool   `json:"active"`
	Phase     string `json:"phase"`
	Filename  string `json:"filename,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Bytes     int64  `json:"bytes"`
	Total     int64  `json:"total"`
	Percent   int    `json:"percent"`
	ElapsedMS int64  `json:"elapsed_ms"`
	Message   string `json:"message,omitempty"`
	Error     string `json:"error,omitempty"`
}

// ProgressFunc 用于向校验器报告压缩包已读取字节数与总字节数。
type ProgressFunc func(processed, total int64)

// progressReader 统计底层 Reader 已读取字节数，并按约 1 MiB / 500ms 节流回调进度。
type progressReader struct {
	r          io.Reader
	total      int64
	n          int64
	cb         ProgressFunc
	lastReport int64
	lastTime   time.Time
}

func newProgressReader(r io.Reader, total int64, cb ProgressFunc) *progressReader {
	return &progressReader{r: r, total: total, cb: cb}
}

func (p *progressReader) Read(buf []byte) (int, error) {
	n, err := p.r.Read(buf)
	if n > 0 {
		p.n += int64(n)
		if p.cb != nil && (p.n-p.lastReport >= 1<<20 || time.Since(p.lastTime) >= 500*time.Millisecond || err != nil) {
			p.lastReport = p.n
			p.lastTime = time.Now()
			total := p.total
			if total <= 0 {
				total = p.n
			}
			p.cb(p.n, total)
		}
	}
	return n, err
}

func fileProgressReader(f *os.File, cb ProgressFunc) io.Reader {
	var total int64
	if fi, err := f.Stat(); err == nil {
		total = fi.Size()
	}
	return newProgressReader(f, total, cb)
}

// Progress 返回上传/校验进度快照（不调用 helper，可被前端高频轮询）。
func (s *Service) Progress() UploadProgress {
	s.progressMu.RLock()
	defer s.progressMu.RUnlock()
	p := s.progress
	if p.Phase == "" {
		p.Phase = "idle"
	}
	if p.Active && !s.progressStarted.IsZero() {
		p.ElapsedMS = time.Since(s.progressStarted).Milliseconds()
	}
	return p
}

func (s *Service) beginProgress(kind, filename string, total int64) {
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	s.progressStarted = time.Now()
	s.progress = UploadProgress{
		Active:   true,
		Phase:    "receiving",
		Filename: filename,
		Kind:     kind,
		Total:    total,
		Message:  "正在接收上传文件…",
	}
}

func (s *Service) updateReceivingProgress(done int64) {
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	if s.progress.Phase != "receiving" {
		return
	}
	s.progress.Bytes = done
	if s.progress.Total > 0 {
		pct := int(done * 100 / s.progress.Total)
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		s.progress.Percent = pct
	}
	s.progress.ElapsedMS = time.Since(s.progressStarted).Milliseconds()
}

func (s *Service) beginValidationProgress(kind, filename string, total int64) {
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	s.progressStarted = time.Now()
	s.progress = UploadProgress{
		Active:   true,
		Phase:    "validating",
		Filename: filename,
		Kind:     kind,
		Total:    total,
		Message:  "正在板端解压校验升级包…",
	}
}

func (s *Service) updateValidationProgress(done, total int64) {
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	if s.progress.Phase != "validating" {
		return
	}
	if total <= 0 {
		total = s.progress.Total
	}
	if total > 0 {
		s.progress.Total = total
	}
	if done < 0 {
		done = 0
	}
	if done > s.progress.Total && s.progress.Total > 0 {
		done = s.progress.Total
	}
	s.progress.Bytes = done
	if s.progress.Total > 0 {
		pct := int(done * 100 / s.progress.Total)
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		s.progress.Percent = pct
	}
	s.progress.ElapsedMS = time.Since(s.progressStarted).Milliseconds()
}

func (s *Service) finishValidationProgress(total int64) {
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	s.progress.Phase = "finishing"
	if total > 0 {
		s.progress.Total = total
		s.progress.Bytes = total
	}
	s.progress.Percent = 100
	s.progress.Message = "校验通过，正在保存暂存信息…"
	s.progress.ElapsedMS = time.Since(s.progressStarted).Milliseconds()
}

func (s *Service) finishProgressDone(filename string, total int64) {
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	s.progress.Active = false
	s.progress.Phase = "done"
	if filename != "" {
		s.progress.Filename = filename
	}
	if total > 0 {
		s.progress.Total = total
		s.progress.Bytes = total
	}
	s.progress.Percent = 100
	s.progress.Message = "升级包校验通过"
	s.progress.Error = ""
	s.progress.ElapsedMS = time.Since(s.progressStarted).Milliseconds()
}

func (s *Service) finishProgressError(msg string) {
	s.progressMu.Lock()
	defer s.progressMu.Unlock()
	if msg == "" {
		msg = "上传或校验失败"
	}
	s.progress.Active = false
	s.progress.Phase = "error"
	s.progress.Error = msg
	s.progress.Message = msg
	if !s.progressStarted.IsZero() {
		s.progress.ElapsedMS = time.Since(s.progressStarted).Milliseconds()
	}
}
