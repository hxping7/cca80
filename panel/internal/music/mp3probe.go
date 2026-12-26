package music

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// mp3Info MP3 探测结果，用于电台统一时间线（时长/码率/音频区偏移）。
type mp3Info struct {
	Duration    float64 // 秒
	AudioStart  int64   // 首个 MPEG 帧的文件偏移
	AudioBytes  int64   // 音频区字节数（不含 ID3 标签）
	BytesPerSec float64 // 平均字节/秒，用于实时节流与中途加入定位
	BitrateKbps int
	FrameLen    int  // 首个帧长度（CBR 对齐用）
	CBR         bool // 是否无 Xing/VBRI 头（按 CBR 公式估算）
	SampleRate  int
}

var (
	mp3BitrateV1 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mp3BitrateV2 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	mp3SampleV1  = [4]int{44100, 48000, 32000, 0}
	mp3SampleV2  = [4]int{22050, 24000, 16000, 0}
	mp3SampleV25 = [4]int{11025, 12000, 8000, 0}
)

type mpegHeader struct {
	version    int // 1, 2, 25
	bitrate    int // kbps
	sampleRate int
	samples    int
	frameLen   int
	mono       bool
}

func parseMPEGHeader(b []byte) (mpegHeader, bool) {
	var h mpegHeader
	if len(b) < 4 || b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return h, false
	}
	verBits := (b[1] >> 3) & 0x03
	layerBits := (b[1] >> 1) & 0x03
	if verBits == 1 || layerBits != 1 { // 仅 Layer III（MP3）
		return h, false
	}
	switch verBits {
	case 3:
		h.version = 1
	case 2:
		h.version = 2
	case 0:
		h.version = 25
	}
	brIdx := int((b[2] >> 4) & 0x0F)
	srIdx := int((b[2] >> 2) & 0x03)
	padding := int((b[2] >> 1) & 0x01)
	if brIdx == 0 || brIdx == 15 || srIdx == 3 {
		return h, false
	}
	if h.version == 1 {
		h.bitrate = mp3BitrateV1[brIdx]
		h.sampleRate = mp3SampleV1[srIdx]
		h.samples = 1152
		if h.bitrate == 0 || h.sampleRate == 0 {
			return h, false
		}
		h.frameLen = (144*h.bitrate*1000)/h.sampleRate + padding
	} else {
		h.bitrate = mp3BitrateV2[brIdx]
		if h.version == 2 {
			h.sampleRate = mp3SampleV2[srIdx]
		} else {
			h.sampleRate = mp3SampleV25[srIdx]
		}
		h.samples = 576
		if h.bitrate == 0 || h.sampleRate == 0 {
			return h, false
		}
		h.frameLen = (72*h.bitrate*1000)/h.sampleRate + padding
	}
	if h.frameLen < 24 {
		return h, false
	}
	h.mono = (b[3] >> 6) == 3
	return h, true
}

func id3v2AudioStart(f *os.File, fileSize int64) int64 {
	head := make([]byte, 10)
	n, err := f.ReadAt(head, 0)
	if err != nil && n < 10 {
		return 0
	}
	if string(head[0:3]) != "ID3" {
		return 0
	}
	size := int64(head[6]&0x7F)<<21 | int64(head[7]&0x7F)<<14 | int64(head[8]&0x7F)<<7 | int64(head[9]&0x7F)
	start := int64(10) + size
	if head[5]&0x10 != 0 { // footer present
		start += 10
	}
	if start < 0 || start >= fileSize {
		return 0
	}
	return start
}

// probeMP3 读取 MP3 首帧与 Xing/VBRI/VBR 信息，估算时长与字节率。
// 运行期仅对实际进入电台的 MP3 调用；解析失败返回错误，由调用方排除该曲目。
func probeMP3(path string) (mp3Info, error) {
	var info mp3Info
	f, err := os.Open(path)
	if err != nil {
		return info, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return info, err
	}
	fileSize := st.Size()
	if fileSize < 16 {
		return info, errors.New("文件过小")
	}
	audioStart := id3v2AudioStart(f, fileSize)
	audioBytes := fileSize - audioStart
	if audioBytes < 16 {
		return info, errors.New("无音频数据")
	}

	bufSize := int64(64 << 10)
	if audioBytes < bufSize {
		bufSize = audioBytes
	}
	buf := make([]byte, bufSize)
	n, err := f.ReadAt(buf, audioStart)
	if err != nil && err != io.EOF {
		return info, err
	}
	buf = buf[:n]

	var hdr mpegHeader
	framePos := -1
	for i := 0; i+4 <= len(buf); i++ {
		if buf[i] != 0xFF || buf[i+1]&0xE0 != 0xE0 {
			continue
		}
		h, ok := parseMPEGHeader(buf[i : i+4])
		if !ok {
			continue
		}
		// 后续帧同步校验（若缓冲区内还有下一帧），避免把随机数据误判为帧头。
		next := i + h.frameLen
		if next+2 <= len(buf) && (buf[next] != 0xFF || buf[next+1]&0xE0 != 0xE0) {
			continue
		}
		hdr = h
		framePos = i
		break
	}
	if framePos < 0 {
		return info, errors.New("未找到有效 MPEG Layer III 帧")
	}

	info = mp3Info{
		AudioStart:  audioStart + int64(framePos),
		AudioBytes:  audioBytes - int64(framePos),
		BitrateKbps: hdr.bitrate,
		FrameLen:    hdr.frameLen,
		SampleRate:  hdr.sampleRate,
		CBR:         true,
	}

	frames := int64(0)
	// 检查 Xing / Info（VBR 头）
	sideInfo := 32
	if hdr.version != 1 {
		sideInfo = 17
	}
	if hdr.mono {
		if hdr.version == 1 {
			sideInfo = 17
		} else {
			sideInfo = 9
		}
	}
	xingOff := framePos + 4 + sideInfo
	if xingOff+8 <= len(buf) {
		tag := string(buf[xingOff : xingOff+4])
		if tag == "Xing" || tag == "Info" {
			flags := binary.BigEndian.Uint32(buf[xingOff+4 : xingOff+8])
			if flags&0x01 != 0 && xingOff+12 <= len(buf) {
				frames = int64(binary.BigEndian.Uint32(buf[xingOff+8 : xingOff+12]))
				if frames > 0 {
					info.CBR = false
				}
			}
		}
	}
	// 检查 VBRI（Fraunhofer VBR 头，固定位于帧起始 +36）
	vbriOff := framePos + 36
	if frames == 0 && vbriOff+18 <= len(buf) && string(buf[vbriOff:vbriOff+4]) == "VBRI" {
		frames = int64(binary.BigEndian.Uint32(buf[vbriOff+14 : vbriOff+18]))
		if frames > 0 {
			info.CBR = false
		}
	}

	if frames > 0 {
		info.Duration = float64(frames) * float64(hdr.samples) / float64(hdr.sampleRate)
	} else {
		info.Duration = float64(info.AudioBytes) * 8 / float64(hdr.bitrate*1000)
	}
	if info.Duration <= 0 || info.Duration > 24*3600 {
		return mp3Info{}, fmt.Errorf("MP3 时长异常（%.2fs）", info.Duration)
	}
	info.BytesPerSec = float64(info.AudioBytes) / info.Duration
	if info.BytesPerSec <= 0 {
		return mp3Info{}, errors.New("MP3 字节率异常")
	}
	return info, nil
}