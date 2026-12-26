package music

import (
	"os"
	"strings"
)

// readTags 尽力解析 mp3 ID3v2 title/artist/album；失败返回空串。
func readTags(path, ext string) (title, artist, album string) {
	if ext != ".mp3" {
		return "", "", ""
	}
	f, err := os.Open(path)
	if err != nil {
		return "", "", ""
	}
	defer f.Close()
	header := make([]byte, 10)
	if _, err := readFull(f, header); err != nil {
		return "", "", ""
	}
	if string(header[0:3]) != "ID3" {
		return "", "", ""
	}
	version := header[3]
	tagSize := synchsafe(header[6:10])
	if tagSize <= 0 {
		return "", "", ""
	}
	data := make([]byte, tagSize)
	if _, err := readFull(f, data); err != nil {
		return "", "", ""
	}
	pos := 0
	for pos+10 <= len(data) {
		frameID := string(data[pos : pos+4])
		if frameID == "\x00\x00\x00\x00" {
			break
		}
		var size int
		if version == 4 {
			size = synchsafe(data[pos+4 : pos+8])
		} else {
			size = int(uint32(data[pos+4])<<24 | uint32(data[pos+5])<<16 | uint32(data[pos+6])<<8 | uint32(data[pos+7]))
		}
		if size <= 0 || pos+10+size > len(data) {
			break
		}
		body := data[pos+10 : pos+10+size]
		switch frameID {
		case "TIT2":
			title = decodeText(body)
		case "TPE1":
			artist = decodeText(body)
		case "TALB":
			album = decodeText(body)
		}
		pos += 10 + size
	}
	return title, artist, album
}

func synchsafe(b []byte) int {
	return int(b[0])<<21 | int(b[1])<<14 | int(b[2])<<7 | int(b[3])
}

func decodeText(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	enc := body[0]
	text := string(body[1:])
	switch enc {
	case 1, 2: // UTF-16 with BOM
		text = strings.ReplaceAll(text, "\xff\xfe", "")
		text = strings.ReplaceAll(text, "\xfe\xff", "")
	}
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\ufffd' {
			return -1
		}
		return r
	}, text))
}

func readFull(f *os.File, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := f.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
